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
final class WebWindow: NSObject, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate {
    let key: String
    let kind: String
    let url: URL
    let window: NSWindow
    let webView: WKWebView
    weak var owner: WebWindowOwner?
    // Hidden by its close button or the page (not minimized, not ⌘H); the status menu lists these.
    private(set) var hiddenByClose = false
    private let closeProxy = CloseMessageProxy()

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
        webView.configuration.userContentController.removeScriptMessageHandler(forName: "sail")
        webView.stopLoading()
        owner?.webWindowDidClose(self)
    }

    // MARK: Navigation policy

    private func isEngineURL(_ u: URL) -> Bool {
        guard let port = owner?.enginePort else { return false }
        return u.scheme == "http" && u.host == "127.0.0.1" && u.port == port
    }

    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction,
                 decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
        guard let target = navigationAction.request.url else {
            decisionHandler(.cancel)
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
