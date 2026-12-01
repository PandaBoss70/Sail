import AppKit
import WebKit

// Receives the page's close request without the web view's controller holding its window alive.
private final class CloseMessageProxy: NSObject, WKScriptMessageHandler {
    weak var window: WebWindow?

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        if message.name == "sail", message.body as? String == "close" {
            MainActor.assumeIsolated { window?.requestClose() }
        }
    }
}

// What the registry needs to hear from a window.
@MainActor
protocol WebWindowOwner: AnyObject {
    var enginePort: Int? { get }
    func webWindowShouldHide(_ window: WebWindow) -> Bool
    func webWindowDidClose(_ window: WebWindow)
    func openInternal(url: URL) -> Bool
}

// A window showing one engine page in a WKWebView. Only the engine's own address loads inside; every other link opens
// in the default browser.
@MainActor
final class WebWindow: NSObject, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate {
    let key: String
    let kind: String
    let url: URL
    let window: NSWindow
    let webView: WKWebView
    weak var owner: WebWindowOwner?
    // Hidden by its close button or the page (not minimized, not ⌘H); the status menu lists these.
    private(set) var hiddenByClose = false
    private let closeProxy = CloseMessageProxy()
    // Downloads the page started (Export preferences, Save text link file). WKDownload's delegate is weak, so they are
    // held here until they end. Each one is written to its own temporary folder first; see the download delegate below.
    private var downloads: [ObjectIdentifier: (download: WKDownload, folder: URL?, name: String)] = [:]

    init(key: String, kind: String, url: URL, title: String, size: NSSize, owner: WebWindowOwner) {
        self.key = key
        self.kind = kind
        self.url = url
        self.owner = owner

        let config = WKWebViewConfiguration()
        let script = WKUserScript(source: "window.sailCloseView=()=>webkit.messageHandlers.sail.postMessage('close')",
                                  injectionTime: .atDocumentStart, forMainFrameOnly: true)
        config.userContentController.addUserScript(script)
        config.userContentController.add(closeProxy, name: "sail")
        webView = WKWebView(frame: NSRect(origin: .zero, size: size), configuration: config)
        webView.autoresizingMask = [.width, .height]

        window = NSWindow(contentRect: NSRect(origin: .zero, size: size),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
        window.title = title
        window.isReleasedWhenClosed = false
        window.contentView = webView
        window.contentMinSize = NSSize(width: min(size.width, 420), height: min(size.height, 260))
        super.init()
        closeProxy.window = self
        window.delegate = self
        webView.navigationDelegate = self
        webView.uiDelegate = self
        webView.load(URLRequest(url: url))
    }

    func show() {
        hiddenByClose = false
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    // The page asked to close (window.sailCloseView) — same rules as the close button.
    func requestClose() {
        if windowShouldClose(window) { window.close() }
    }

    // MARK: NSWindowDelegate

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        if owner?.webWindowShouldHide(self) ?? false {
            hiddenByClose = true
            window.orderOut(nil)
            return false
        }
        return true
    }

    func windowWillClose(_ notification: Notification) {
        for entry in downloads.values {
            entry.download.cancel(nil)
            if let folder = entry.folder { try? FileManager.default.removeItem(at: folder) }
        }
        downloads.removeAll()
        webView.configuration.userContentController.removeScriptMessageHandler(forName: "sail")
        webView.stopLoading()
        owner?.webWindowDidClose(self)
    }

    // MARK: Navigation policy

    private func isEngineURL(_ u: URL) -> Bool {
        guard let port = owner?.enginePort else { return false }
        return u.scheme == "http" && u.host == "127.0.0.1" && u.port == port
    }

    // A file the engine page made or serves may be saved: blob: URLs of the engine's origin, data: URLs, and engine
    // addresses, and only while the window shows an engine page. Nothing remote is ever fetched through a download.
    private func isEngineDownload(_ u: URL) -> Bool {
        guard let shown = webView.url, isEngineURL(shown) else { return false }
        switch u.scheme?.lowercased() {
        case "blob":
            // blob:http://127.0.0.1:<port>/<uuid> — the part after "blob:" is the origin that made it.
            let inner = String(u.absoluteString.dropFirst("blob:".count))
            return URL(string: inner).map(isEngineURL) ?? false
        case "data":
            return true
        default:
            return isEngineURL(u)
        }
    }

    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction,
                 decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
        guard let target = navigationAction.request.url else {
            decisionHandler(.cancel)
            return
        }
        // <a download> (the page's Export preferences and Save text link file buttons) becomes a download only for
        // files of the engine page itself; anything else is refused, never fetched or sent to the browser.
        if navigationAction.shouldPerformDownload {
            decisionHandler(isEngineDownload(target) ? .download : .cancel)
            return
        }
        let mainFrame = navigationAction.targetFrame?.isMainFrame ?? true
        // The window itself shows only the engine's pages. A frame inside a page may also hold about:, data: or
        // blob: content the page made itself.
        let allowed = mainFrame
            ? isEngineURL(target) || target.absoluteString == "about:blank"
            : isEngineURL(target) || ["about", "data", "blob"].contains(target.scheme ?? "")
        if allowed {
            decisionHandler(.allow)
            return
        }
        decisionHandler(.cancel)
        // A frame inside the page never sends the user to the browser; a link the page follows does.
        if mainFrame { Self.openExternally(target) }
    }

    // A response the web view cannot show, or one sent as an attachment, is saved as a file when it came from the
    // engine page; from anywhere else it is refused.
    func webView(_ webView: WKWebView, decidePolicyFor navigationResponse: WKNavigationResponse,
                 decisionHandler: @escaping @MainActor (WKNavigationResponsePolicy) -> Void) {
        let attachment = (navigationResponse.response as? HTTPURLResponse)
            .flatMap { $0.value(forHTTPHeaderField: "Content-Disposition") }
            .map { $0.lowercased().hasPrefix("attachment") } ?? false
        guard attachment || !navigationResponse.canShowMIMEType else {
            decisionHandler(.allow)
            return
        }
        if let u = navigationResponse.response.url, isEngineDownload(u) {
            decisionHandler(.download)
        } else {
            decisionHandler(.cancel)
        }
    }

    func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
        track(download)
    }

    func webView(_ webView: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) {
        track(download)
    }

    private func track(_ download: WKDownload) {
        download.delegate = self
        downloads[ObjectIdentifier(download)] = (download, nil, "")
    }

    // MARK: Downloads
    //
    // The page frees its blob: URL a second after it starts the download, so the bytes are written at once to a new
    // private temporary folder, and the Save panel opens when they are complete. Cancel deletes the temporary copy.

    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse, suggestedFilename: String,
                  completionHandler: @escaping @MainActor (URL?) -> Void) {
        let id = ObjectIdentifier(download)
        let name = Self.safeFileName(suggestedFilename)
        do {
            let folder = FileManager.default.temporaryDirectory
                .appendingPathComponent("Sail-save-" + UUID().uuidString, isDirectory: true)
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false,
                                                    attributes: [.posixPermissions: 0o700])
            downloads[id]?.folder = folder
            downloads[id]?.name = name
            completionHandler(folder.appendingPathComponent(name))
        } catch {
            NSLog("Sail: could not prepare a file to save: %@", String(describing: error))
            downloads[id] = nil
            completionHandler(nil)
        }
    }

    func downloadDidFinish(_ download: WKDownload) {
        let id = ObjectIdentifier(download)
        guard let entry = downloads.removeValue(forKey: id), let folder = entry.folder else { return }
        let temp = folder.appendingPathComponent(entry.name)
        let panel = NSSavePanel()
        panel.nameFieldStringValue = entry.name
        panel.canCreateDirectories = true
        panel.isExtensionHidden = false
        let finish: (NSApplication.ModalResponse) -> Void = { response in
            defer { try? FileManager.default.removeItem(at: folder) }
            guard response == .OK, let dest = panel.url else { return }
            do {
                // The panel already asked before replacing an existing file.
                if FileManager.default.fileExists(atPath: dest.path) {
                    _ = try FileManager.default.replaceItemAt(dest, withItemAt: temp)
                } else {
                    try FileManager.default.moveItem(at: temp, to: dest)
                }
            } catch {
                let alert = NSAlert(error: error)
                alert.beginSheetModal(for: self.window)
            }
        }
        if window.isVisible {
            panel.beginSheetModal(for: window, completionHandler: finish)
        } else {
            finish(panel.runModal())
        }
    }

    func download(_ download: WKDownload, didFailWithError error: Error, resumeData: Data?) {
        if let entry = downloads.removeValue(forKey: ObjectIdentifier(download)), let folder = entry.folder {
            try? FileManager.default.removeItem(at: folder)
        }
        NSLog("Sail: a file could not be saved: %@", String(describing: error))
    }

    // The name the page suggested, as a plain file name: no folders, never empty or hidden.
    private static func safeFileName(_ s: String) -> String {
        var name = (s as NSString).lastPathComponent
            .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: ":", with: "_")
        while name.hasPrefix(".") { name.removeFirst() }
        return name.isEmpty ? "Sail-file" : name
    }

    // target=_blank and window.open: an engine page with a window kind opens as a Sail window, anything else in the
    // default browser. No new web view is created here.
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                 for navigationAction: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if let target = navigationAction.request.url {
            if !(isEngineURL(target) && (owner?.openInternal(url: target) ?? false)) {
                Self.openExternally(target)
            }
        }
        return nil
    }

    // Only web and mail links leave the app; anything else (file:, custom app schemes) is dropped.
    static func openExternally(_ url: URL) {
        guard let scheme = url.scheme?.lowercased(), ["http", "https", "mailto"].contains(scheme) else {
            NSLog("Sail: dropped a link with an unsupported scheme: %@", url.scheme ?? "(none)")
            return
        }
        NSWorkspace.shared.open(url)
    }

    // The engine stays up when the page's web content process dies; load the page again.
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        webView.load(URLRequest(url: url))
    }

    // MARK: JavaScript dialogs and file inputs (the page uses confirm, prompt and <input type=file>)

    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping @MainActor () -> Void) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        alert.beginSheetModal(for: window) { _ in completionHandler() }
    }

    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping @MainActor (Bool) -> Void) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")
        alert.beginSheetModal(for: window) { response in completionHandler(response == .alertFirstButtonReturn) }
    }

    func webView(_ webView: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String, defaultText: String?,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping @MainActor (String?) -> Void) {
        let alert = NSAlert()
        alert.messageText = prompt
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 300, height: 24))
        field.stringValue = defaultText ?? ""
        alert.accessoryView = field
        alert.addButton(withTitle: "OK")
        alert.addButton(withTitle: "Cancel")
        alert.window.initialFirstResponder = field
        alert.beginSheetModal(for: window) { response in
            completionHandler(response == .alertFirstButtonReturn ? field.stringValue : nil)
        }
    }

    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping @MainActor ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        panel.canChooseDirectories = parameters.allowsDirectories
        panel.canChooseFiles = true
        panel.beginSheetModal(for: window) { response in
            completionHandler(response == .OK ? panel.urls : nil)
        }
    }
}
