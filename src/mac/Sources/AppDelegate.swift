import AppKit

// Runs body on the main thread from the run loop rather than the main dispatch queue. NSApp.terminate waits for the
// engine in a nested run loop; if it was called from a block on the main dispatch queue, that queue cannot run another
// block until it returns, so everything terminate depends on is delivered this way.
func onMainRunLoop(_ body: @escaping @MainActor @Sendable () -> Void) {
    RunLoop.main.perform(inModes: [.common, .modalPanel]) {
        MainActor.assumeIsolated { body() }
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private let registry = WindowRegistry()
    private let notifier = Notifier()
    private var engine: EngineProcess?
    private var statusItem: NSStatusItem?
    private var ready = false
    // "open" and "notify" lines that arrive before "ready" (the engine's scheduler starts before it reports ready);
    // replayed in order once the main window is set up.
    private var pendingBeforeReady: [HostMessage] = []
    private var quitting = false
    private var waitingForEngine = false
    private var dataDir = URL(fileURLWithPath: NSHomeDirectory())

    // MARK: Startup

    func applicationDidFinishLaunching(_ notification: Notification) {
        // The same app opened from a second place (the DMG and Applications) is a second process. Hand over to the copy
        // that is already running and leave quietly, before a second engine is started.
        if let other = Self.otherRunningSail() {
            quitQuietly(showing: other)
            return
        }
        NSApp.mainMenu = buildMainMenu()
        setUpStatusItem()
        startEngine()
    }

    // Another running process with this app's bundle identifier, if any. A development run of the bare host binary has
    // no bundle identifier and skips this; the engine's data-folder lock still stops a second engine.
    private static func otherRunningSail() -> NSRunningApplication? {
        guard let id = Bundle.main.bundleIdentifier else { return nil }
        let me = ProcessInfo.processInfo.processIdentifier
        return NSRunningApplication.runningApplications(withBundleIdentifier: id)
            .first { $0.processIdentifier != me && !$0.isTerminated }
    }

    // Brings the running Sail forward and ends this process without an alert. Opening the running app's own bundle asks
    // Launch Services to reopen it (its applicationShouldHandleReopen shows the main window, even when that was closed to
    // the menu bar); it sends no Apple Event of ours, so no Automation permission is involved.
    private func quitQuietly(showing other: NSRunningApplication?) {
        quitting = true
        if let other {
            if let url = other.bundleURL {
                let config = NSWorkspace.OpenConfiguration()
                config.activates = true
                NSWorkspace.shared.openApplication(at: url, configuration: config) { _, error in
                    if let error { NSLog("Sail: could not bring the running Sail forward: %@", String(describing: error)) }
                    onMainRunLoop { NSApp.terminate(nil) }
                }
                return
            }
            if #available(macOS 14, *) {
                other.activate()
            } else {
                other.activate(options: [.activateIgnoringOtherApps])
            }
        }
        onMainRunLoop { NSApp.terminate(nil) }
    }

    // SAIL_DATA_DIR from the environment is kept (development and tests); the app's own folder otherwise.
    private static func resolveDataDir() throws -> URL {
        if let d = ProcessInfo.processInfo.environment["SAIL_DATA_DIR"], !d.isEmpty {
            return URL(fileURLWithPath: d, isDirectory: true)
        }
        let support = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask,
                                                  appropriateFor: nil, create: true)
        let dir = support.appendingPathComponent("Sail", isDirectory: true)
        if !FileManager.default.fileExists(atPath: dir.path) {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true,
                                                    attributes: [.posixPermissions: 0o700])
        }
        return dir
    }

    // SAIL_ENGINE_PATH is for development runs of the bare host binary; the app uses the engine next to itself.
    private static func enginePath() -> URL {
        if let p = ProcessInfo.processInfo.environment["SAIL_ENGINE_PATH"], !p.isEmpty {
            return URL(fileURLWithPath: p)
        }
        return Bundle.main.bundleURL.appendingPathComponent("Contents/MacOS/sail-engine")
    }

    private func startEngine() {
        do {
            dataDir = try Self.resolveDataDir()
            let e = EngineProcess(executable: Self.enginePath(), dataDir: dataDir)
            e.onMessage = { [weak self] m in self?.handle(m) }
            e.onExit = { [weak self] status in self?.engineExited(status) }
            engine = e
            try e.start()
        } catch {
            NSLog("Sail: the engine could not start: %@", String(describing: error))
            failAndQuit()
            return
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 20) { [weak self] in
            guard let self, !self.ready, !self.quitting else { return }
            NSLog("Sail: the engine did not report ready within 20 s")
            self.failAndQuit()
        }
    }

    // MARK: Engine messages

    private func handle(_ m: HostMessage) {
        switch m.op {
        case "ready":
            guard let s = m.url, let url = URL(string: s), url.port != nil else {
                NSLog("Sail: ready without a usable address")
                return
            }
            let first = !ready
            ready = true
            registry.setMainAddress(url)
            if first {
                registry.showMain()
                let pending = pendingBeforeReady
                pendingBeforeReady = []
                pending.forEach(handle)
            }
        case "open", "notify":
            guard ready else {
                pendingBeforeReady.append(m)
                return
            }
            if m.op == "notify" {
                notifier.post(title: m.title ?? "Sail", body: m.body ?? "")
                return
            }
            guard let kind = m.kind, let s = m.url, let url = URL(string: s) else { return }
            registry.open(kind: kind, url: url, title: m.title ?? "Sail")
        case "raise":
            registry.showMain()
        default:
            NSLog("Sail: unknown host op %@", m.op)
        }
    }

    private func engineExited(_ status: Int32) {
        guard !quitting else { return }
        if status == EngineProcess.alreadyRunningExitCode {
            NSLog("Sail: another Sail is already using the data folder; quitting quietly")
            quitQuietly(showing: Self.otherRunningSail())
            return
        }
        NSLog("Sail: the engine ended on its own (status %d)", status)
        failAndQuit()
    }

    private func failAndQuit() {
        guard !quitting else { return }
        quitting = true
        if let engine, engine.isRunning {
            engine.requestQuit()
            engine.terminate()
        }
        let logDir = (dataDir.path as NSString).abbreviatingWithTildeInPath
        onMainRunLoop {
            let alert = NSAlert()
            alert.alertStyle = .critical
            alert.messageText = "Sail stopped unexpectedly. The log is in \(logDir)."
            alert.addButton(withTitle: "Quit")
            NSApp.activate(ignoringOtherApps: true)
            alert.runModal()
            NSApp.terminate(nil)
        }
    }

    // MARK: Reopen and quit

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        registry.showMain()
        return false
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        quitting = true
        guard let engine, engine.isRunning else { return .terminateNow }
        // A second Quit while the engine is stopping: the first one finishes the job.
        if waitingForEngine { return .terminateCancel }
        waitingForEngine = true
        engine.requestQuit()
        DispatchQueue.global(qos: .userInitiated).async {
            if !engine.waitForExit(timeout: 5) {
                NSLog("Sail: the engine did not stop within 5 s; sending SIGTERM")
                engine.terminate()
                _ = engine.waitForExit(timeout: 2)
            }
            onMainRunLoop { NSApp.reply(toApplicationShouldTerminate: true) }
        }
        return .terminateLater
    }

    // MARK: Menus

    private func buildMainMenu() -> NSMenu {
        let main = NSMenu()

        let app = NSMenu(title: "Sail")
        app.addItem(withTitle: "About Sail", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        app.addItem(.separator())
        app.addItem(withTitle: "Hide Sail", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        app.addItem(.separator())
        app.addItem(withTitle: "Quit Sail", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        addSubmenu(app, to: main)

        let edit = NSMenu(title: "Edit")
        edit.addItem(withTitle: "Undo", action: Selector(("undo:")), keyEquivalent: "z")
        let redo = edit.addItem(withTitle: "Redo", action: Selector(("redo:")), keyEquivalent: "z")
        redo.keyEquivalentModifierMask = [.command, .shift]
        edit.addItem(.separator())
        edit.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        edit.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        addSubmenu(edit, to: main)

        let window = NSMenu(title: "Window")
        window.addItem(withTitle: "Minimize", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        window.addItem(withTitle: "Close", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
        window.addItem(.separator())
        window.addItem(withTitle: "Bring All to Front", action: #selector(NSApplication.arrangeInFront(_:)), keyEquivalent: "")
        addSubmenu(window, to: main)
        NSApp.windowsMenu = window

        return main
    }

    private func addSubmenu(_ menu: NSMenu, to main: NSMenu) {
        let item = NSMenuItem(title: menu.title, action: nil, keyEquivalent: "")
        item.submenu = menu
        main.addItem(item)
    }

    // MARK: Status item

    private func setUpStatusItem() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        item.button?.image = Self.menuBarIcon()
        item.button?.toolTip = "Sail"
        let menu = NSMenu()
        menu.delegate = self
        item.menu = menu
        statusItem = item
    }

    // The template icon from the bundle's Resources; an SF Symbol when it is missing, so the item is never empty.
    private static func menuBarIcon() -> NSImage? {
        if let image = Bundle.main.image(forResource: "MenuBarIcon") {
            image.size = NSSize(width: 18, height: 18)
            image.isTemplate = true
            return image
        }
        let symbol = NSImage(systemSymbolName: "sailboat", accessibilityDescription: "Sail")
            ?? NSImage(systemSymbolName: "arrow.down.circle", accessibilityDescription: "Sail")
        symbol?.isTemplate = true
        return symbol
    }

    // Rebuilt each time it opens so hidden progress windows are current.
    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let open = menu.addItem(withTitle: "Open Sail", action: #selector(openSail(_:)), keyEquivalent: "")
        open.target = self
        for w in registry.hiddenProgressWindows {
            // The engine's title already reads "Sail · Download progress — <file name>".
            let item = menu.addItem(withTitle: w.window.title,
                                    action: #selector(showHiddenWindow(_:)), keyEquivalent: "")
            item.target = self
            item.representedObject = w.key
        }
        menu.addItem(.separator())
        menu.addItem(withTitle: "Quit Sail", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "")
    }

    @objc private func openSail(_ sender: Any?) {
        registry.showMain()
    }

    @objc private func showHiddenWindow(_ sender: NSMenuItem) {
        if let key = sender.representedObject as? String { registry.show(key: key) }
    }
}
