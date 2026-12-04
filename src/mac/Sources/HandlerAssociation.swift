import AppKit
import UniformTypeIdentifiers

// Who opens magnet links and .torrent files. The engine's Settings switch asks for a change ("assoc" op); this sets
// the default handlers with NSWorkspace and reports who has them as an "assoc-state" line for the engine's stdin
// (read by hostDispatch in src/host_channel.go). Turning it on remembers the handlers it replaces; turning it off gives
// them back, or leaves the system's choice alone when none was remembered (a default cannot be unset).
@MainActor
final class HandlerAssociation {
    enum Target: CaseIterable, Sendable {
        case magnet, torrent
    }

    static let torrentTypeID = "org.bittorrent.torrent"
    // A change waits this long for macOS (which may ask the user first) before the state is reported anyway.
    static let stepTimeout: TimeInterval = 60

    // Called with the "assoc-state …" line after each change finishes.
    var onState: ((String) -> Void)?

    private let app: URL
    private let defaults: UserDefaults
    private var busy = false
    private var next: Bool? // the latest request that arrived while one was running
    private var step = 0 // tells a late completion from the current one

    init(app: URL = Bundle.main.bundleURL, defaults: UserDefaults = .standard) {
        self.app = app
        self.defaults = defaults
    }

    private static func previousKey(_ t: Target) -> String {
        switch t {
        case .magnet: return "PreviousMagnetHandler"
        case .torrent: return "PreviousTorrentHandler"
        }
    }

    // MARK: State

    private static var torrentType: UTType? { UTType(torrentTypeID) }

    private func handler(_ t: Target) -> URL? {
        switch t {
        case .magnet:
            guard let probe = URL(string: "magnet:?") else { return nil }
            return NSWorkspace.shared.urlForApplication(toOpen: probe)
        case .torrent:
            guard let type = Self.torrentType else { return nil }
            return NSWorkspace.shared.urlForApplication(toOpen: type)
        }
    }

    // Any copy of Sail (by bundle identifier), not only this one.
    private func isSail(_ url: URL) -> Bool {
        SailBundle.isSail(url, ownURL: app)
    }

    // "sail", "other" or "none" for one target.
    func value(_ t: Target) -> String {
        guard let h = handler(t) else { return "none" }
        return isSail(h) ? "sail" : "other"
    }

    func stateLine() -> String {
        #"assoc-state {"magnet":""# + value(.magnet) + #"","torrent":""# + value(.torrent) + #""}"#
    }

    // True while a change is running (macOS may still be asking the user).
    var isBusy: Bool { busy }

    // MARK: Change

    // Starts a change; one runs at a time and only the latest waiting request is kept.
    func request(on: Bool) {
        if busy {
            next = on
            return
        }
        busy = true
        // macOS asks the user to confirm some of these changes and cancels them at once (userCanceledErr) when the
        // asking app is not the active one. The switch is in Sail's own window, so this is normally a no-op.
        NSApp.activate(ignoringOtherApps: true)
        run(on, Target.allCases[...])
    }

    private func run(_ on: Bool, _ remaining: ArraySlice<Target>) {
        guard let t = remaining.first else {
            finish()
            return
        }
        let rest = remaining.dropFirst()
        apply(on, t) { [weak self] in self?.run(on, rest) }
    }

    private func finish() {
        onState?(stateLine())
        busy = false
        if let n = next {
            next = nil
            request(on: n)
        }
    }

    private func apply(_ on: Bool, _ t: Target, done: @escaping @MainActor @Sendable () -> Void) {
        let key = Self.previousKey(t)
        let current = handler(t)
        let target: URL
        if on {
            if let current, isSail(current) {
                done()
                return
            }
            if let current { // not Sail's (checked above), so never a copy of Sail
                defaults.set(current.path, forKey: key)
            } else {
                defaults.removeObject(forKey: key)
            }
            target = app
        } else {
            guard let current, isSail(current) else {
                done() // not Sail's: nothing to give back
                return
            }
            guard let previous = defaults.string(forKey: key), FileManager.default.fileExists(atPath: previous),
                  !isSail(URL(fileURLWithPath: previous)) else {
                NSLog("Sail: no earlier handler to give the %@ type back to; leaving it as it is", String(describing: t))
                done()
                return
            }
            target = URL(fileURLWithPath: previous)
        }
        set(target, for: t) { [weak self] error in
            if let error {
                NSLog("Sail: could not change who opens %@: %@", String(describing: t), String(describing: error))
            } else if !on {
                self?.defaults.removeObject(forKey: key)
            }
            done()
        }
    }

    private struct TimedOut: Error {}
    private struct NoTorrentType: Error {}

    private func set(_ appURL: URL, for t: Target, completion: @escaping @MainActor @Sendable (Error?) -> Void) {
        step += 1
        let id = step
        let finish: @MainActor @Sendable (Error?) -> Void = { [weak self] error in
            guard let self, self.step == id else { return }
            self.step += 1
            completion(error)
        }
        let back: @Sendable (Error?) -> Void = { error in
            DispatchQueue.main.async { MainActor.assumeIsolated { finish(error) } }
        }
        switch t {
        case .magnet:
            NSWorkspace.shared.setDefaultApplication(at: appURL, toOpenURLsWithScheme: "magnet", completion: back)
        case .torrent:
            guard let type = Self.torrentType else {
                finish(NoTorrentType())
                return
            }
            NSWorkspace.shared.setDefaultApplication(at: appURL, toOpen: type, completion: back)
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + Self.stepTimeout) {
            MainActor.assumeIsolated { finish(TimedOut()) }
        }
    }
}
