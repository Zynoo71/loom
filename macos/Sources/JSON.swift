import Foundation

/// A JSON value that keeps what a Swift dictionary loses: the order of an object's members, and numbers as written.
/// providers.json is the user's file, often written by hand; PUT /config writes it as sent, so an edit here changes
/// only what it changes.
indirect enum JSON: Equatable {
    case object([(String, JSON)])
    case array([JSON])
    case string(String)
    case number(String)
    case bool(Bool)
    case null

    static func == (a: JSON, b: JSON) -> Bool {
        switch (a, b) {
        case let (.object(x), .object(y)): x.count == y.count && zip(x, y).allSatisfy { $0.0 == $1.0 && $0.1 == $1.1 }
        case let (.array(x), .array(y)): x == y
        case let (.string(x), .string(y)): x == y
        case let (.number(x), .number(y)): x == y
        case let (.bool(x), .bool(y)): x == y
        case (.null, .null): true
        default: false
        }
    }

    subscript(key: String) -> JSON? {
        get {
            guard case .object(let members) = self else { return nil }
            return members.first { $0.0 == key }?.1
        }
        set {
            guard case .object(var members) = self else { return }
            if let index = members.firstIndex(where: { $0.0 == key }) {
                if let newValue { members[index].1 = newValue } else { members.remove(at: index) }
            } else if let newValue {
                members.append((key, newValue))
            }
            self = .object(members)
        }
    }

    var string: String? { if case .string(let string) = self { string } else { nil } }
    var array: [JSON]? { if case .array(let items) = self { items } else { nil } }
    var bool: Bool? { if case .bool(let bool) = self { bool } else { nil } }

    /// The members named first come first, in that order, before the others.
    func moving(_ first: [String]) -> JSON {
        guard case .object(let members) = self else { return self }
        let movedMembers = first.compactMap { name in members.first { $0.0 == name } }
        return .object(movedMembers + members.filter { !first.contains($0.0) })
    }

    struct ParseError: LocalizedError {
        let offset: Int, reason: String
        var errorDescription: String? { L("\(reason) at character \(offset + 1)") }
    }

    init(parsing text: String) throws {
        var parser = Parser(bytes: Array(text.utf8))
        parser.skipWhitespace()
        self = try parser.value()
        parser.skipWhitespace()
        if parser.position < parser.bytes.count { throw ParseError(offset: parser.position, reason: L("Unexpected text after the JSON")) }
    }

    private struct Parser {
        private static let whitespace: [UInt8] = [0x20, 0x0A, 0x0D, 0x09]
        private static let highSurrogates: Range<UInt32> = 0xD800..<0xDC00
        private static let lowSurrogateBase: UInt32 = 0xDC00, supplementaryPlaneBase: UInt32 = 0x10000

        let bytes: [UInt8]
        var position = 0

        private func isAt(_ character: Unicode.Scalar) -> Bool {
            position < bytes.count && bytes[position] == UInt8(ascii: character)
        }

        mutating func skipWhitespace() {
            while position < bytes.count, Self.whitespace.contains(bytes[position]) { position += 1 }
        }

        func fail(_ reason: String) -> ParseError { ParseError(offset: position, reason: reason) }

        mutating func value() throws -> JSON {
            guard position < bytes.count else { throw fail(L("Unexpected end of the JSON")) }
            switch bytes[position] {
            case UInt8(ascii: "{"):
                position += 1
                var members: [(String, JSON)] = []
                skipWhitespace()
                if isAt("}") { position += 1; return .object(members) }
                while true {
                    skipWhitespace()
                    guard isAt("\"") else { throw fail(L("Expected a member name")) }
                    let name = try quotedString()
                    skipWhitespace()
                    guard isAt(":") else { throw fail(L("Expected ':'")) }
                    position += 1
                    skipWhitespace()
                    members.append((name, try value()))
                    skipWhitespace()
                    guard position < bytes.count else { throw fail(L("Unexpected end of the JSON")) }
                    if isAt(",") { position += 1; continue }
                    if isAt("}") { position += 1; return .object(members) }
                    throw fail(L("Expected ',' or '}'"))
                }
            case UInt8(ascii: "["):
                position += 1
                var items: [JSON] = []
                skipWhitespace()
                if isAt("]") { position += 1; return .array(items) }
                while true {
                    skipWhitespace()
                    items.append(try value())
                    skipWhitespace()
                    guard position < bytes.count else { throw fail(L("Unexpected end of the JSON")) }
                    if isAt(",") { position += 1; continue }
                    if isAt("]") { position += 1; return .array(items) }
                    throw fail(L("Expected ',' or ']'"))
                }
            case UInt8(ascii: "\""):
                return .string(try quotedString())
            case UInt8(ascii: "t"): return try literal("true", .bool(true))
            case UInt8(ascii: "f"): return try literal("false", .bool(false))
            case UInt8(ascii: "n"): return try literal("null", .null)
            default:
                let start = position
                while position < bytes.count, "+-0123456789.eE".utf8.contains(bytes[position]) { position += 1 }
                let number = String(decoding: bytes[start..<position], as: UTF8.self)
                guard !number.isEmpty, Double(number) != nil else { position = start; throw fail(L("Unexpected character")) }
                return .number(number)
            }
        }

        mutating func literal(_ word: String, _ value: JSON) throws -> JSON {
            let expected = Array(word.utf8)
            guard position + expected.count <= bytes.count, Array(bytes[position..<position + expected.count]) == expected else {
                throw fail(L("Unexpected character"))
            }
            position += expected.count
            return value
        }

        /// Starts at the opening quote.
        mutating func quotedString() throws -> String {
            position += 1
            var unescaped = [UInt8]()
            while position < bytes.count {
                let byte = bytes[position]
                position += 1
                if byte == UInt8(ascii: "\"") { return String(decoding: unescaped, as: UTF8.self) }
                guard byte == UInt8(ascii: "\\") else { unescaped.append(byte); continue }
                guard position < bytes.count else { break }
                let escape = bytes[position]
                position += 1
                switch escape {
                case UInt8(ascii: "n"): unescaped.append(0x0A)
                case UInt8(ascii: "t"): unescaped.append(0x09)
                case UInt8(ascii: "r"): unescaped.append(0x0D)
                case UInt8(ascii: "b"): unescaped.append(0x08)
                case UInt8(ascii: "f"): unescaped.append(0x0C)
                case UInt8(ascii: "u"):
                    var code = try fourHexDigits()
                    if Self.highSurrogates.contains(code), isAt("\\"), position + 1 < bytes.count, bytes[position + 1] == UInt8(ascii: "u") {
                        position += 2
                        let lowSurrogate = try fourHexDigits()
                        code = Self.supplementaryPlaneBase + ((code - Self.highSurrogates.lowerBound) << 10) + (lowSurrogate - Self.lowSurrogateBase)
                    }
                    unescaped.append(contentsOf: Array(String(Character(Unicode.Scalar(code) ?? "\u{FFFD}")).utf8))
                default: unescaped.append(escape) // \" \\ \/
                }
            }
            throw fail(L("Unterminated string"))
        }

        mutating func fourHexDigits() throws -> UInt32 {
            guard position + 4 <= bytes.count, let code = UInt32(String(decoding: bytes[position..<position + 4], as: UTF8.self), radix: 16) else {
                throw fail(L("Bad \\u escape"))
            }
            position += 4
            return code
        }
    }

    /// Indented two spaces, as the gateway writes providers.json.
    var text: String {
        var written = ""
        write(&written, indent: "")
        return written
    }

    private func write(_ out: inout String, indent: String) {
        let innerIndent = indent + "  "
        switch self {
        case .object(let members):
            if members.isEmpty { out += "{}"; return }
            out += "{\n"
            for (index, (name, value)) in members.enumerated() {
                out += innerIndent + JSON.quote(name) + ": "
                value.write(&out, indent: innerIndent)
                out += index < members.count - 1 ? ",\n" : "\n"
            }
            out += indent + "}"
        case .array(let items):
            if items.isEmpty { out += "[]"; return }
            out += "[\n"
            for (index, item) in items.enumerated() {
                out += innerIndent
                item.write(&out, indent: innerIndent)
                out += index < items.count - 1 ? ",\n" : "\n"
            }
            out += indent + "]"
        case .string(let string): out += JSON.quote(string)
        case .number(let number): out += number
        case .bool(let bool): out += bool ? "true" : "false"
        case .null: out += "null"
        }
    }

    static func quote(_ text: String) -> String {
        var quoted = "\""
        for scalar in text.unicodeScalars {
            switch scalar {
            case "\"": quoted += "\\\""
            case "\\": quoted += "\\\\"
            case "\n": quoted += "\\n"
            case "\r": quoted += "\\r"
            case "\t": quoted += "\\t"
            case _ where scalar.value < 0x20: quoted += String(format: "\\u%04x", scalar.value)
            default: quoted.unicodeScalars.append(scalar)
            }
        }
        return quoted + "\""
    }
}
