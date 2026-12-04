import Foundation

// Runs the Go engine as a child process. Its stdout is read all the time on a background handler (the engine writes
// under a lock and would block on a full pipe); lines with the host prefix go to onMessage on the main queue. Its
// stdin stays open: writing "quit" ends it cleanly, and closing stdin (the host going away) ends it too.
final class EngineProcess: @unchecked Sendable {
    // The engine exits with this status, before it reports ready, when another engine already holds the same data folder
    // (hostExitAlreadyRunning in src/host_channel.go). It is a quiet quit, not a failure.
    static let alreadyRunningExitCode: Int32 = 64

    let executable: URL
    let dataDir: URL
    var onMessage: (@MainActor (HostMessage) -> Void)?
    var onExit: (@MainActor (Int32) -> Void)?

    private let process = Process()
    private let stdinPipe = Pipe()
    private let stdoutPipe = Pipe()
    private let exited = DispatchGroup()
    // Writes to the engine's stdin, in order and off the main thread (a full pipe must not stall the app).
    private let writeQueue = DispatchQueue(label: "io.github.pandaboss70.sail.engine-stdin")
    private var lines = LineBuffer() // used only by the stdout handler, which runs serially

    init(executable: URL, dataDir: URL) {
        self.executable = executable
        self.dataDir = dataDir
    }

    var isRunning: Bool { process.isRunning }

    func start() throws {
        var env = ProcessInfo.processInfo.environment
        env["SAIL_HOST"] = "mac"
        env["SAIL_DATA_DIR"] = dataDir.path
        process.executableURL = executable
        process.environment = env
        process.currentDirectoryURL = dataDir
        process.standardInput = stdinPipe
        process.standardOutput = stdoutPipe
        // stderr is inherited: the engine's own log file under the data folder is the record that matters.

        stdoutPipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let chunk = handle.availableData
            guard let self else { return }
            if chunk.isEmpty {
                handle.readabilityHandler = nil
                if let rest = self.lines.finish() { self.handle(line: rest) }
                return
            }
            for line in self.lines.append(chunk) { self.handle(line: line) }
        }

        exited.enter()
        process.terminationHandler = { [weak self] p in
            let status = p.terminationStatus
            guard let self else { return }
            self.exited.leave()
            DispatchQueue.main.async {
                MainActor.assumeIsolated { self.onExit?(status) }
            }
        }
        do {
            try process.run()
        } catch {
            exited.leave()
            throw error
        }
    }

    private func handle(line: String) {
        switch HostLine.parse(line) {
        case .message(let m):
            DispatchQueue.main.async {
                MainActor.assumeIsolated { self.onMessage?(m) }
            }
        case .malformed(let why):
            NSLog("Sail: skipped a malformed host line (%@): %@", why, String(line.prefix(200)))
        case .other:
            break
        }
    }

    // Asks the engine to stop. A write to an engine that already ended fails quietly (SIGPIPE is ignored in main).
    func requestQuit() {
        send("quit")
    }

    // Queues one line (no newline in it) for the engine's stdin and returns at once. Lines are written in the order
    // they were sent and never interleave.
    func send(_ line: String) {
        let handle = stdinPipe.fileHandleForWriting
        let data = Data((line + "\n").utf8)
        writeQueue.async {
            do {
                try handle.write(contentsOf: data)
            } catch {
                NSLog("Sail: could not write to the engine (%@): %@", String(line.prefix(40)), String(describing: error))
            }
        }
    }

    // Waits until the engine has ended or the timeout passes. Returns true when it has ended.
    func waitForExit(timeout: TimeInterval) -> Bool {
        exited.wait(timeout: .now() + timeout) == .success
    }

    func terminate() {
        if process.isRunning { process.terminate() }
    }
}
