import Foundation

// Watches the job behind a preflight or progress window and says when the window has done its job, like the poll in
// src/desktop_windows.go: every 3 s GET <base>state ({"state":{"Jobs":[{"ID","Status"}]}}); a preflight window
// ends once its job is no longer pending, a progress window once its job is complete, and either ends after 3 failed
// polls in a row. Runs on its own queue; only onDone runs on the main thread.
final class JobWatch: @unchecked Sendable {
    struct StateReply: Decodable {
        struct Inner: Decodable {
            let jobs: [JobStatus]?
            enum CodingKeys: String, CodingKey { case jobs = "Jobs" }
        }
        let state: Inner
        // The engine's reply map uses "state" (lowercase) at the top; the job list and job fields keep Go's
        // field names. Decodable matches keys exactly, unlike Go's decoder on Windows.
        enum CodingKeys: String, CodingKey { case state }
    }

    struct JobStatus: Decodable {
        let id: String
        let status: String?
        enum CodingKeys: String, CodingKey {
            case id = "ID"
            case status = "Status"
        }
    }

    static let watchedKinds: Set<String> = ["preflight", "progress"]

    // The value after "#<kind>=" in an engine address, decoded the way the engine encodes it (url.QueryEscape).
    static func fragmentValue(_ url: URL, kind: String) -> String? {
        let s = url.absoluteString
        guard let marker = s.range(of: "#" + kind + "=") else { return nil }
        let raw = String(s[marker.upperBound...]).replacingOccurrences(of: "+", with: " ")
        return raw.removingPercentEncoding ?? raw
    }

    // The engine address without its fragment, which the API paths are relative to.
    static func base(of url: URL) -> String {
        let s = url.absoluteString
        return s.firstIndex(of: "#").map { String(s[..<$0]) } ?? s
    }

    // Whether the window for this job has done its job.
    static func shouldClose(kind: String, jobID: String, jobs: [JobStatus]) -> Bool {
        for j in jobs where j.id == jobID {
            if kind == "preflight" && j.status != "pending" { return true }
            if kind == "progress" && j.status == "complete" { return true }
        }
        return false
    }

    private let kind: String
    private let jobID: String
    private let stateURL: URL
    private let onDone: @MainActor @Sendable () -> Void
    private let queue = DispatchQueue(label: "io.github.pandaboss70.sail.jobwatch")
    private var timer: DispatchSourceTimer?
    private var fails = 0
    private var inFlight = false
    private var stopped = false

    init?(windowURL: URL, kind: String, onDone: @escaping @MainActor @Sendable () -> Void) {
        guard Self.watchedKinds.contains(kind), let id = Self.fragmentValue(windowURL, kind: kind),
              let state = URL(string: Self.base(of: windowURL) + "state") else { return nil }
        self.kind = kind
        self.jobID = id
        self.stateURL = state
        self.onDone = onDone
    }

    func start() {
        queue.async {
            let t = DispatchSource.makeTimerSource(queue: self.queue)
            t.schedule(deadline: .now() + 3, repeating: 3)
            t.setEventHandler { self.poll() } // released when stop() or the end cancels the timer
            t.resume()
            self.timer = t
        }
    }

    func stop() {
        queue.async {
            self.stopped = true
            self.timer?.cancel()
            self.timer = nil
        }
    }

    private func poll() {
        guard !stopped, !inFlight else { return }
        inFlight = true
        var req = URLRequest(url: stateURL, timeoutInterval: 2)
        req.setValue("1", forHTTPHeaderField: "X-Sail")
        URLSession.shared.dataTask(with: req) { [weak self] data, response, _ in
            guard let self else { return }
            let ok = (response as? HTTPURLResponse)?.statusCode == 200
            let reply = ok ? data.flatMap { try? JSONDecoder().decode(StateReply.self, from: $0) } : nil
            self.queue.async { self.finish(reply) }
        }.resume()
    }

    private func finish(_ reply: StateReply?) {
        inFlight = false
        guard !stopped else { return }
        var done = false
        if let reply {
            fails = 0
            done = Self.shouldClose(kind: kind, jobID: jobID, jobs: reply.state.jobs ?? [])
        } else {
            fails += 1
            done = fails >= 3
        }
        guard done else { return }
        stopped = true
        timer?.cancel()
        timer = nil
        let onDone = self.onDone
        DispatchQueue.main.async { onDone() }
    }
}
