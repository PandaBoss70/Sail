// Checks the host line parser in src/mac/Sources/HostMessage.swift. Run from the repository root:
//   swiftc -parse-as-library src/mac/Sources/HostMessage.swift src/mac/Tests/parse_test.swift -o /tmp/sail-parse-test && /tmp/sail-parse-test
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

        if failures.isEmpty {
            print("OK")
        } else {
            print("FAIL: " + failures.joined(separator: ", "))
            exit(1)
        }
    }
}
