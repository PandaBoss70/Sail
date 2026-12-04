import AppKit

// Owns every web window: the main window and one window per kind + URL fragment. A progress window that the user
// closes is only hidden and stays listed in the status menu; other separate windows close for good.
@MainActor
final class WindowRegistry: WebWindowOwner {
    static let mainKey = "main"
    static let kinds = ["preflight", "progress", "quality", "complete", "playlistdone", "torrentadd"]

    private(set) var mainAddress: URL?
    private(set) var enginePort: Int?
    private var windows: [String: WebWindow] = [:]
    private var order: [String] = [] // creation order, for a stable status menu
    private var watches: [String: JobWatch] = [:]

    func setMainAddress(_ url: URL) {
        mainAddress = url
        enginePort = url.port
    }

    // MARK: Main window

    func showMain() {
        guard let address = mainAddress else { return }
        if let w = windows[Self.mainKey] {
            w.show()
            return
        }
        let w = WebWindow(key: Self.mainKey, kind: "main", url: address, title: "Sail Downloads",
                          size: NSSize(width: 1100, height: 720), owner: self)
        w.window.center()
        w.window.setFrameAutosaveName("SailMain")
        add(w)
        w.show()
    }

    // MARK: Separate windows

    // The sizes the pages were laid out for: fitWindow in src/window_policy.go (points here, 96-dpi pixels there),
    // kept inside the screen's visible area with the same 12-point margin.
    static func size(for kind: String, visible: NSRect?) -> NSSize {
        var size: NSSize
        switch kind {
        case "preflight": size = NSSize(width: 700, height: 700)
        case "progress": size = NSSize(width: 780, height: 720)
        case "quality": size = NSSize(width: 780, height: 760)
        case "complete": size = NSSize(width: 700, height: 560)
        case "playlistdone": size = NSSize(width: 700, height: 620)
        case "torrentadd": size = NSSize(width: 700, height: 760)
        default: size = NSSize(width: 700, height: 700)
        }
        if let visible {
            let titleBar: CGFloat = 32
            size.width = min(size.width, max(visible.width - 24, 320))
            size.height = min(size.height, max(visible.height - 24 - titleBar, 240))
        }
        return size
    }

    // The text after "#" in an engine address, or "" when there is none.
    static func fragment(of url: URL) -> String {
        let s = url.absoluteString
        guard let hash = s.firstIndex(of: "#") else { return "" }
        return String(s[s.index(after: hash)...])
    }

    // The window kind named by a fragment such as "progress=ID", if it is one Sail shows separately.
    static func kind(ofFragment fragment: String) -> String? {
        guard let eq = fragment.firstIndex(of: "=") else { return nil }
        let k = String(fragment[..<eq])
        return kinds.contains(k) ? k : nil
    }

    func open(kind: String, url: URL, title: String) {
        let key = kind + Self.fragment(of: url)
        if let w = windows[key] {
            w.show()
            return
        }
        let screen = NSScreen.screens.first { NSMouseInRect(NSEvent.mouseLocation, $0.frame, false) } ?? NSScreen.main
        let w = WebWindow(key: key, kind: kind, url: url, title: title,
                          size: Self.size(for: kind, visible: screen?.visibleFrame), owner: self)
        w.window.center()
        add(w)
        if let watch = JobWatch(windowURL: url, kind: kind, onDone: { [weak self] in self?.close(key: key) }) {
            watches[key] = watch
            watch.start()
        }
        w.show()
    }

    // Closes a window for good, whatever its kind (a finished preflight or progress window).
    func close(key: String) {
        windows[key]?.window.close()
    }

    // A page link to an engine address with a window kind (window.open of #progress=…) becomes a Sail window.
    func openInternal(url: URL) -> Bool {
        guard let kind = Self.kind(ofFragment: Self.fragment(of: url)) else { return false }
        open(kind: kind, url: url, title: "Sail")
        return true
    }

    private func add(_ w: WebWindow) {
        windows[w.key] = w
        order.append(w.key)
    }

    // Progress windows hidden by their close button, for the status menu.
    var hiddenProgressWindows: [WebWindow] {
        order.compactMap { windows[$0] }.filter { $0.kind == "progress" && $0.hiddenByClose }
    }

    func show(key: String) {
        windows[key]?.show()
    }

    // MARK: WebWindowOwner

    func webWindowShouldHide(_ window: WebWindow) -> Bool {
        window.kind == "main" || window.kind == "progress"
    }

    func webWindowDidClose(_ window: WebWindow) {
        windows[window.key] = nil
        order.removeAll { $0 == window.key }
        watches.removeValue(forKey: window.key)?.stop()
        if window.kind == "quality" { clearVideoView(window.url) }
    }

    // A closed quality window must release its video view in the engine, or the next video request is refused.
    // Mirrors the kind == "quality" defer in src/desktop_windows.go.
    private func clearVideoView(_ url: URL) {
        guard var id = JobWatch.fragmentValue(url, kind: "quality") else { return }
        if id.hasPrefix("#") { id.removeFirst() }
        guard let base = URL(string: JobWatch.base(of: url) + "desktop-video"),
              let body = try? JSONSerialization.data(withJSONObject: ["Action": "clear-view", "ID": id]) else { return }
        var req = URLRequest(url: base, timeoutInterval: 2)
        req.httpMethod = "POST"
        req.setValue("1", forHTTPHeaderField: "X-Sail")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = body
        URLSession.shared.dataTask(with: req) { _, _, error in
            if let error { NSLog("Sail: clear-view for a closed video window failed: %@", String(describing: error)) }
        }.resume()
    }
}
