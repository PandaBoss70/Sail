import AppKit

// Owns every web window: the main window and one window per kind + URL fragment. A progress window that the user
// closes is only hidden and stays listed in the status menu; other separate windows close for good.
@MainActor
final class WindowRegistry: WebWindowOwner {
    static let mainKey = "main"
    static let kinds = ["preflight", "progress", "quality", "complete", "playlistdone"]

    private(set) var mainAddress: URL?
    private(set) var enginePort: Int?
    private var windows: [String: WebWindow] = [:]
    private var order: [String] = [] // creation order, for a stable status menu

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

    static func size(for kind: String) -> NSSize {
        switch kind {
        case "preflight": return NSSize(width: 560, height: 520)
        case "progress": return NSSize(width: 520, height: 360)
        case "quality": return NSSize(width: 560, height: 560)
        case "complete", "playlistdone": return NSSize(width: 480, height: 300)
        default: return NSSize(width: 560, height: 520)
        }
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
        let w = WebWindow(key: key, kind: kind, url: url, title: title, size: Self.size(for: kind), owner: self)
        w.window.center()
        add(w)
        w.show()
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
        order.compactMap { windows[$0] }.filter { $0.kind == "progress" && !$0.window.isVisible }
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
        if window.kind == "quality" { clearVideoView(window.url) }
    }

    // A closed quality window must release its video view in the engine, or the next video request is refused.
    // Mirrors the kind == "quality" defer in src/desktop_windows.go.
    private func clearVideoView(_ url: URL) {
        let s = url.absoluteString
        guard let marker = s.range(of: "#quality=") else { return }
        var raw = String(s[marker.upperBound...])
        if raw.hasPrefix("#") { raw.removeFirst() }
        let id = raw.removingPercentEncoding ?? raw
        guard let base = URL(string: String(s[..<marker.lowerBound]) + "desktop-video"),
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
