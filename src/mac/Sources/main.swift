import AppKit

// A write to the engine's stdin after it ended must fail with an error, not kill the app.
signal(SIGPIPE, SIG_IGN)

MainActor.assumeIsolated {
    let app = NSApplication.shared
    let delegate = AppDelegate()
    app.delegate = delegate
    app.setActivationPolicy(.regular)

    // SIGTERM and SIGINT (logout, `kill`, Ctrl-C in a development run) quit through the normal path, so the engine
    // is told to stop and given time to save its state.
    var signalSources: [DispatchSourceSignal] = []
    for sig in [SIGTERM, SIGINT] {
        signal(sig, SIG_IGN)
        let source = DispatchSource.makeSignalSource(signal: sig, queue: .main)
        source.setEventHandler { onMainRunLoop { NSApp.terminate(nil) } }
        source.resume()
        signalSources.append(source)
    }

    app.run()
    withExtendedLifetime((delegate, signalSources)) {}
}
