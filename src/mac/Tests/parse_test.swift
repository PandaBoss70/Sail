// Checks the host line parser (src/mac/Sources/HostMessage.swift), the window-closing rules of JobWatch.swift and the
// link lines of LinkRouter.swift and the Sail check of SailBundle.swift. Run from the repository root:
//   swiftc -parse-as-library src/mac/Sources/HostMessage.swift src/mac/Sources/JobWatch.swift src/mac/Sources/LinkRouter.swift src/mac/Sources/SailBundle.swift src/mac/Tests/parse_test.swift -o /tmp/sail-parse-test && /tmp/sail-parse-test
// Prints OK, or the failed checks and exits 1.
import Foundation

@main
struct ParseTest {
    static var failures: [String] = []

    static func check(_ ok: Bool, _ what: String) {
        if !ok { failures.append(what) }
    }

    static func main() {
        // An open line, exactly as hostEmit in src/host_channel.go writes it.
        let open = #"@sail-host {"op":"open","url":"http://127.0.0.1:5000/tok/#progress=j1","kind":"progress","title":"Sail · Download progress"}"#
        check(HostLine.parse(open) == .message(HostMessage(op: "open", url: "http://127.0.0.1:5000/tok/#progress=j1",
                                                           kind: "progress", title: "Sail · Download progress", body: nil)),
              "open line")

        // Fields the engine leaves out when empty.
        check(HostLine.parse(#"@sail-host {"op":"raise"}"#) == .message(HostMessage(op: "raise", url: nil, kind: nil, title: nil, body: nil)),
              "raise line")

        // assoc and front, exactly as src/torrent_assoc_darwin.go and src/player_front_darwin.go write them.
        check(HostLine.parse(#"@sail-host {"op":"assoc","on":true}"#) == .message(HostMessage(op: "assoc", url: nil, kind: nil, title: nil, body: nil, on: true)),
              "assoc on")
        check(HostLine.parse(#"@sail-host {"op":"assoc","on":false}"#) == .message(HostMessage(op: "assoc", url: nil, kind: nil, title: nil, body: nil, on: false)),
              "assoc off")
        check(HostLine.parse(#"@sail-host {"op":"front","pid":4321}"#) == .message(HostMessage(op: "front", url: nil, kind: nil, title: nil, body: nil, pid: 4321)),
              "front pid")
        if case .malformed = HostLine.parse(#"@sail-host {"op":"front","pid":"12"}"#) {} else { failures.append("pid must be a number") }

        // Banner and log lines are not for the host.
        check(HostLine.parse("Sail 1.2.3 (development build)") == .other, "banner line ignored")
        check(HostLine.parse("http://127.0.0.1:5000/tok/") == .other, "address line ignored")
        check(HostLine.parse(#" @sail-host {"op":"raise"}"#) == .other, "prefix must start the line")

        // Malformed JSON is reported, not fatal.
        if case .malformed = HostLine.parse("@sail-host {not json") {} else { failures.append("malformed JSON") }
        if case .malformed = HostLine.parse(#"@sail-host {"url":"x"}"#) {} else { failures.append("missing op") }

        // Lines split across reads, CRLF, and a last line without a newline.
        var buffer = LineBuffer()
        var lines = buffer.append(Data("banner\n@sail-host {\"op\":\"re".utf8))
        lines += buffer.append(Data("ady\",\"url\":\"http://127.0.0.1:1/t/\"}\r\n@sail-host {\"op\":\"raise\"}".utf8))
        check(lines.count == 2, "two complete lines")
        check(lines.count == 2 && HostLine.parse(lines[1]) == .message(HostMessage(op: "ready", url: "http://127.0.0.1:1/t/",
                                                                                 kind: nil, title: nil, body: nil)),
              "line joined across reads")
        let rest = buffer.finish()
        check(rest.map { HostLine.parse($0) } == .message(HostMessage(op: "raise", url: nil, kind: nil, title: nil, body: nil)),
              "unterminated last line")
        check(buffer.finish() == nil, "buffer empty after finish")

        // JobWatch: the engine's /state reply and when a preflight or progress window is done.
        // Trimmed from a real GET <base>state reply of the engine (captured 2026-12-02), with two jobs added in the
        // same shape: lowercase "state" at the top, Go field names below it.
        let reply = #"{"desktop":true,"state":{"Jobs":[{"ID":"a","Name":"big.bin","Status":"pending","URL":"http://127.0.0.1:47993/big.bin"},{"ID":"b","Name":"b.bin","Status":"complete"},{"ID":"c","Name":"c.bin","Status":"running"}]},"version":"0.8.2 Beta build 2"}"#
        check((try? JSONDecoder().decode(JobWatch.StateReply.self, from: Data(#"{"State":{"Jobs":[]}}"#.utf8))) == nil,
              "the capitalised key is not the engine's")
        let jobs = (try? JSONDecoder().decode(JobWatch.StateReply.self, from: Data(reply.utf8)))?.state.jobs ?? []
        check(jobs.count == 3, "state reply decoded")
        check(!JobWatch.shouldClose(kind: "preflight", jobID: "a", jobs: jobs), "preflight stays while pending")
        check(JobWatch.shouldClose(kind: "preflight", jobID: "c", jobs: jobs), "preflight closes once not pending")
        check(JobWatch.shouldClose(kind: "progress", jobID: "b", jobs: jobs), "progress closes when complete")
        check(!JobWatch.shouldClose(kind: "progress", jobID: "c", jobs: jobs), "progress stays while running")
        check(!JobWatch.shouldClose(kind: "progress", jobID: "gone", jobs: jobs), "unknown job keeps the window")
        let watched = URL(string: "http://127.0.0.1:5000/tok/#progress=a+b%2Fc")!
        check(JobWatch.fragmentValue(watched, kind: "progress") == "a b/c", "fragment id decoded like url.QueryEscape")
        check(JobWatch.base(of: watched) == "http://127.0.0.1:5000/tok/", "base address")
        check(JobWatch(windowURL: watched, kind: "quality", onDone: {}) == nil, "only preflight and progress are watched")

        // LinkRouter: what macOS opens becomes a "link" line for the engine, held until ready.
        let magnet = URL(string: "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=a%20b")!
        let anyFile: (URL) -> Bool = { _ in true }
        check(LinkRouter.line(for: magnet, isTorrentFile: anyFile)
                == #"link {"url":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=a%20b"}"#, "magnet line")
        check(LinkRouter.line(for: URL(string: "MAGNET:?xt=urn:btih:00")!, isTorrentFile: anyFile) != nil, "scheme case ignored")
        check(LinkRouter.line(for: URL(string: "magnet:xt=urn:btih:00")!, isTorrentFile: anyFile) == nil, "magnet without ?")
        // The engine's 8192-byte cap on a magnet link holds in the host too: one byte over is dropped.
        let base = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn="
        let atCap = URL(string: base + String(repeating: "a", count: LinkRouter.maxMagnetBytes - base.utf8.count))!
        let overCap = URL(string: base + String(repeating: "a", count: LinkRouter.maxMagnetBytes - base.utf8.count + 1))!
        check(LinkRouter.maxMagnetBytes == 8192, "magnet cap matches the engine")
        check(LinkRouter.line(for: atCap, isTorrentFile: anyFile) != nil, "magnet of 8192 bytes kept")
        check(LinkRouter.line(for: overCap, isTorrentFile: anyFile) == nil, "magnet over 8192 bytes dropped")
        var capRouter = LinkRouter()
        check(capRouter.route(overCap, isTorrentFile: anyFile) == nil, "long magnet not queued")
        check(capRouter.queuedURLs.isEmpty, "nothing queued for a long magnet")
        check(LinkRouter.line(for: URL(string: "https://example.com/a.torrent")!, isTorrentFile: anyFile) == nil, "web URL dropped")
        check(LinkRouter.line(for: URL(string: "file:///x.torrent")!, isTorrentFile: anyFile) == #"link {"path":"/x.torrent"}"#,
              "torrent file line")
        check(LinkRouter.line(for: URL(string: "file:///A%20b/X.TORRENT")!, isTorrentFile: anyFile) == #"link {"path":"/A b/X.TORRENT"}"#,
              "torrent file path decoded, extension case ignored")
        check(LinkRouter.line(for: URL(string: "file:///x.pdf")!, isTorrentFile: anyFile) == nil, "pdf dropped")
        check(LinkRouter.line(for: URL(string: "file:///x.torrent")!, isTorrentFile: { _ in false }) == nil, "not a usable file")
        check(LinkRouter.line(for: URL(fileURLWithPath: "/a\"quote\".torrent"), isTorrentFile: anyFile)
                == #"link {"path":"/a\"quote\".torrent"}"#, "path JSON-escaped")

        // The real file check: a regular, non-empty file of at most 10 MiB, links followed; a folder is not one.
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("sail-parse-test-\(getpid())")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let small = dir.appendingPathComponent("s.torrent"), empty = dir.appendingPathComponent("e.torrent")
        let big = dir.appendingPathComponent("b.torrent"), folder = dir.appendingPathComponent("f.torrent")
        let link = dir.appendingPathComponent("l.torrent")
        FileManager.default.createFile(atPath: small.path, contents: Data("d4:infoe".utf8))
        FileManager.default.createFile(atPath: empty.path, contents: Data())
        FileManager.default.createFile(atPath: big.path, contents: Data(count: LinkRouter.maxTorrentBytes + 1))
        try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try? FileManager.default.createSymbolicLink(at: link, withDestinationURL: small)
        check(LinkRouter.isSmallRegularFile(small), "small torrent accepted")
        check(!LinkRouter.isSmallRegularFile(empty), "empty file refused")
        check(!LinkRouter.isSmallRegularFile(big), "file over 10 MiB refused")
        check(!LinkRouter.isSmallRegularFile(folder), "folder refused")
        check(LinkRouter.isSmallRegularFile(link), "link to a torrent accepted")
        check(!LinkRouter.isSmallRegularFile(dir.appendingPathComponent("missing.torrent")), "missing file refused")
        check(LinkRouter.line(for: small) == "link " + #"{"path":""# + small.path + #""}"#, "default file check")

        // Queued before ready, flushed in order, then straight through.
        var router = LinkRouter()
        check(router.route(magnet, isTorrentFile: anyFile) == [], "held before ready")
        check(router.route(URL(string: "file:///x.pdf")!, isTorrentFile: anyFile) == nil, "pdf not taken")
        check(router.route(URL(string: "file:///x.torrent")!, isTorrentFile: anyFile) == [], "file held before ready")
        check(router.queuedURLs == [magnet, URL(string: "file:///x.torrent")!], "queued URLs in order")
        let flushed = router.becomeReady()
        check(flushed == [LinkRouter.line(for: magnet)!, #"link {"path":"/x.torrent"}"#], "flushed in order")
        check(router.queuedURLs.isEmpty && router.becomeReady().isEmpty, "queue empty after flush")
        check(router.route(magnet) == [LinkRouter.line(for: magnet)!], "sent at once after ready")
        check(router.route(URL(string: "file:///x.pdf")!) == nil, "pdf not taken after ready")

        // SailBundle: any copy of Sail is Sail (Launch Services keeps defaults by bundle identifier).
        let apps = FileManager.default.temporaryDirectory.appendingPathComponent("sail-bundle-test-\(getpid())")
        defer { try? FileManager.default.removeItem(at: apps) }
        func fakeApp(_ name: String, id: String?) -> URL {
            let app = apps.appendingPathComponent(name + ".app", isDirectory: true)
            let contents = app.appendingPathComponent("Contents", isDirectory: true)
            try? FileManager.default.createDirectory(at: contents, withIntermediateDirectories: true)
            var info: [String: Any] = ["CFBundleName": name, "CFBundlePackageType": "APPL"]
            if let id { info["CFBundleIdentifier"] = id }
            if let data = try? PropertyListSerialization.data(fromPropertyList: info, format: .xml, options: 0) {
                try? data.write(to: contents.appendingPathComponent("Info.plist"))
            }
            return app
        }
        let sailID = "io.github.pandaboss70.sail"
        let mine = fakeApp("Sail", id: sailID), otherCopy = fakeApp("Sail copy", id: sailID)
        let fdm = fakeApp("Other", id: "org.example.other"), noID = fakeApp("NoID", id: nil)
        check(SailBundle.isSail(mine, ownID: sailID, ownURL: mine), "this copy is Sail")
        check(SailBundle.isSail(otherCopy, ownID: sailID, ownURL: mine), "another copy of Sail is Sail")
        check(!SailBundle.isSail(fdm, ownID: sailID, ownURL: mine), "another app is not Sail")
        check(!SailBundle.isSail(noID, ownID: sailID, ownURL: mine), "a bundle without an id at another path is not Sail")
        check(SailBundle.isSail(otherCopy, ownID: nil, ownURL: otherCopy), "no own id: same path is Sail")
        check(!SailBundle.isSail(mine, ownID: nil, ownURL: otherCopy), "no own id: another path is not Sail")

        if failures.isEmpty {
            print("OK")
        } else {
            print("FAIL: " + failures.joined(separator: ", "))
            exit(1)
        }
    }
}
