import Foundation

// One message from the engine. Mirrors hostMessage in src/host_channel.go: every field but op is left out when empty.
// on is set by "assoc" (Sail should open magnet links and .torrent files, or give them back), pid by "front" (the
// player process to bring forward).
struct HostMessage: Decodable, Equatable {
    let op: String
    let url: String?
    let kind: String?
    let title: String?
    let body: String?
    var on: Bool? = nil
    var pid: Int? = nil
}

// The engine writes "@sail-host " followed by one JSON object on a line. Every other line (banner, logs) is not for
// the host.
enum HostLine {
    static let prefix = "@sail-host "

    enum Result: Equatable {
        case message(HostMessage)
        case other
        case malformed(String)
    }

    static func parse(_ line: String) -> Result {
        var text = line
        if text.hasSuffix("\r") { text.removeLast() }
        guard text.hasPrefix(prefix) else { return .other }
        let json = Data(text.dropFirst(prefix.count).utf8)
        do {
            return .message(try JSONDecoder().decode(HostMessage.self, from: json))
        } catch {
            return .malformed(String(describing: error))
        }
    }
}

// Splits a byte stream into lines. Bytes after the last newline wait for the next chunk.
struct LineBuffer {
    private var pending = Data()

    mutating func append(_ chunk: Data) -> [String] {
        pending.append(chunk)
        var lines: [String] = []
        while let nl = pending.firstIndex(of: 0x0A) {
            let line = pending[pending.startIndex..<nl]
            lines.append(String(decoding: line, as: UTF8.self))
            pending = Data(pending[pending.index(after: nl)...])
        }
        return lines
    }

    // The rest of the stream when it ends without a final newline.
    mutating func finish() -> String? {
        defer { pending = Data() }
        return pending.isEmpty ? nil : String(decoding: pending, as: UTF8.self)
    }
}
