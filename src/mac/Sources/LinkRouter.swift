import Foundation

// Turns what macOS asks Sail to open (magnet links, .torrent files) into "link" lines for the engine's stdin and holds
// them until the engine has reported ready: it reads stdin only after that. Lines come out in the order they arrived.
// Mirrors hostDispatch's "link" case in src/host_channel.go, which checks everything again.
struct LinkRouter {
    // maxLinkTorrentBytes in src/torrent_assoc.go.
    static let maxTorrentBytes = 10 << 20
    // hostMaxLine in src/host_channel.go; a longer line is skipped by the engine.
    static let maxLineBytes = 1 << 20
    // The engine's cap on a magnet link (src/torrent_api.go and src/torrent_assoc.go): a longer one is never added.
    static let maxMagnetBytes = 8192

    private(set) var ready = false
    private var queued: [(url: URL, line: String)] = []

    // The URLs still waiting for the engine, oldest first (handed to another running Sail when this one leaves).
    var queuedURLs: [URL] { queued.map(\.url) }

    // The stdin line for an opened URL, or nil when it is not one Sail takes: a magnet link ("magnet:?…") becomes
    // link {"url":…} (at most maxMagnetBytes long, as the engine requires), a file URL of a regular .torrent file of at most 10 MiB becomes link {"path":…}.
    static func line(for url: URL, isTorrentFile: (URL) -> Bool = LinkRouter.isSmallRegularFile) -> String? {
        let line: String?
        if url.isFileURL {
            guard url.pathExtension.lowercased() == "torrent", isTorrentFile(url) else { return nil }
            line = encode(key: "path", value: url.path)
        } else {
            let s = url.absoluteString
            guard s.lowercased().hasPrefix("magnet:?") else { return nil }
            guard s.utf8.count <= maxMagnetBytes else {
                NSLog("Sail: dropped a magnet link of %d bytes (the limit is %d)", s.utf8.count, maxMagnetBytes)
                return nil
            }
            line = encode(key: "url", value: s)
        }
        guard let line, line.utf8.count < maxLineBytes else { return nil }
        return line
    }

    // A regular file (after links) that is not empty and not over maxTorrentBytes, as the engine requires.
    static func isSmallRegularFile(_ url: URL) -> Bool {
        let resolved = url.resolvingSymlinksInPath()
        guard let v = try? resolved.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey]),
              v.isRegularFile == true, let size = v.fileSize else { return false }
        return size > 0 && size <= maxTorrentBytes
    }

    private static func encode(key: String, value: String) -> String? {
        guard let data = try? JSONSerialization.data(withJSONObject: [key: value], options: [.withoutEscapingSlashes]),
              let json = String(data: data, encoding: .utf8) else { return nil }
        return "link " + json
    }

    // Takes an opened URL; returns nil when it is not one Sail takes, else the lines to write now (none before ready).
    mutating func route(_ url: URL, isTorrentFile: (URL) -> Bool = LinkRouter.isSmallRegularFile) -> [String]? {
        guard let line = Self.line(for: url, isTorrentFile: isTorrentFile) else { return nil }
        if ready { return [line] }
        queued.append((url, line))
        return []
    }

    // The engine is ready: returns every queued line in order. Later URLs go straight through.
    mutating func becomeReady() -> [String] {
        ready = true
        defer { queued = [] }
        return queued.map(\.line)
    }

    // Forgets the queued URLs (they were handed elsewhere).
    mutating func dropQueued() {
        queued = []
    }
}
