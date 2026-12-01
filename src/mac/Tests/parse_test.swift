// Checks the host line parser (src/mac/Sources/HostMessage.swift) and the window-closing rules of JobWatch.swift.
// Run from the repository root:
//   swiftc -parse-as-library src/mac/Sources/HostMessage.swift src/mac/Sources/JobWatch.swift src/mac/Tests/parse_test.swift -o /tmp/sail-parse-test && /tmp/sail-parse-test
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

        if failures.isEmpty {
            print("OK")
        } else {
            print("FAIL: " + failures.joined(separator: ", "))
            exit(1)
        }
    }
}
