package simpletrayhost

/**
 * Minimal JSON codec for the host wire format.
 *
 * Protocol messages are flat JSON objects. Keeping the codec self-contained makes this binding
 * dependency-free and easy to port to another language.
 */
internal object Wire {

    fun encode(fields: Map<String, Any?>): String {
        val out = StringBuilder(64)
        out.append('{')
        var first = true
        for ((key, value) in fields) {
            if (value == null) continue
            if (!first) out.append(',')
            first = false
            appendJsonString(out, key)
            out.append(':')
            when (value) {
                is String -> appendJsonString(out, value)
                is Boolean, is Byte, is Short, is Int, is Long -> out.append(value.toString())
                is Float, is Double -> out.append(value.toString())
                else -> throw IllegalArgumentException(
                    "unsupported JSON value for '$key': ${value::class.qualifiedName}",
                )
            }
        }
        out.append('}')
        return out.toString()
    }

    fun decode(line: String): TrayHost.Event {
        val obj = parseObject(line)
        return when (obj.string("type")) {
            "ready" -> TrayHost.Event.Ready(
                pid = obj.number("pid")?.toLong() ?: 0L,
                protocol = obj.number("protocol")?.toInt() ?: 0,
            )

            "click" -> {
                val id = obj.string("id") ?: return TrayHost.Event.Unknown(line)
                TrayHost.Event.Click(id, obj.boolean("checked"))
            }

            "ack" -> {
                val ref = obj.string("ref") ?: return TrayHost.Event.Unknown(line)
                TrayHost.Event.Ack(ref, obj.string("id"))
            }

            "error" -> TrayHost.Event.TrayError(
                code = obj.string("code") ?: "UNKNOWN",
                message = obj.string("message") ?: "",
                fatal = obj.boolean("fatal") ?: false,
            )

            else -> TrayHost.Event.Unknown(line)
        }
    }

    private fun Map<String, Any?>.string(key: String): String? = this[key] as? String

    private fun Map<String, Any?>.number(key: String): Number? = this[key] as? Number

    private fun Map<String, Any?>.boolean(key: String): Boolean? = this[key] as? Boolean

    private fun parseObject(text: String): Map<String, Any?> {
        val value = Parser(text).parseDocument()
        require(value is Map<*, *>) { "top-level JSON value must be an object" }
        @Suppress("UNCHECKED_CAST")
        return value as Map<String, Any?>
    }

    private fun appendJsonString(out: StringBuilder, value: String) {
        out.append('"')
        for (ch in value) {
            when (ch) {
                '"' -> out.append("\\\"")
                '\\' -> out.append("\\\\")
                '\b' -> out.append("\\b")
                '\u000C' -> out.append("\\f")
                '\n' -> out.append("\\n")
                '\r' -> out.append("\\r")
                '\t' -> out.append("\\t")
                else -> if (ch < ' ') out.append("\\u%04x".format(ch.code)) else out.append(ch)
            }
        }
        out.append('"')
    }

    private class Parser(private val text: String) {
        private var index = 0

        fun parseDocument(): Any? {
            val value = readValue()
            skipWhitespace()
            if (index != text.length) fail("trailing characters")
            return value
        }

        private fun readValue(): Any? {
            skipWhitespace()
            if (index >= text.length) fail("unexpected end of input")
            return when (val ch = text[index]) {
                '{' -> readObject()
                '[' -> readArray()
                '"' -> readString()
                't' -> readLiteral("true", true)
                'f' -> readLiteral("false", false)
                'n' -> readLiteral("null", null)
                else -> if (ch == '-' || ch.isDigit()) readNumber() else fail("unexpected character '$ch'")
            }
        }

        private fun readObject(): Map<String, Any?> {
            expect('{')
            val result = LinkedHashMap<String, Any?>()
            skipWhitespace()
            if (peek() == '}') {
                index++
                return result
            }
            while (true) {
                skipWhitespace()
                val key = readString()
                skipWhitespace()
                expect(':')
                result[key] = readValue()
                skipWhitespace()
                when (peek()) {
                    ',' -> index++
                    '}' -> {
                        index++
                        return result
                    }

                    else -> fail("expected ',' or '}'")
                }
            }
        }

        private fun readArray(): List<Any?> {
            expect('[')
            val result = ArrayList<Any?>()
            skipWhitespace()
            if (peek() == ']') {
                index++
                return result
            }
            while (true) {
                result += readValue()
                skipWhitespace()
                when (peek()) {
                    ',' -> index++
                    ']' -> {
                        index++
                        return result
                    }

                    else -> fail("expected ',' or ']'")
                }
            }
        }

        private fun readString(): String {
            expect('"')
            val result = StringBuilder()
            while (true) {
                if (index >= text.length) fail("unterminated string")
                when (val ch = text[index++]) {
                    '"' -> return result.toString()
                    '\\' -> readEscape(result)
                    else -> {
                        if (ch < ' ') fail("unescaped control character")
                        result.append(ch)
                    }
                }
            }
        }

        private fun readEscape(out: StringBuilder) {
            if (index >= text.length) fail("unterminated escape")
            when (val escape = text[index++]) {
                '"' -> out.append('"')
                '\\' -> out.append('\\')
                '/' -> out.append('/')
                'b' -> out.append('\b')
                'f' -> out.append('\u000C')
                'n' -> out.append('\n')
                'r' -> out.append('\r')
                't' -> out.append('\t')
                'u' -> {
                    if (index + 4 > text.length) fail("truncated unicode escape")
                    val hex = text.substring(index, index + 4)
                    val code = hex.toIntOrNull(16) ?: fail("invalid unicode escape \\u$hex")
                    out.append(code.toChar())
                    index += 4
                }

                else -> fail("invalid escape '\\$escape'")
            }
        }

        private fun readLiteral(literal: String, value: Any?): Any? {
            if (!text.startsWith(literal, index)) fail("expected $literal")
            index += literal.length
            return value
        }

        private fun readNumber(): Number {
            val start = index
            if (text[index] == '-') index++
            if (index >= text.length || !text[index].isDigit()) fail("invalid number")
            while (index < text.length && text[index].isDigit()) index++

            var decimal = false
            if (index < text.length && text[index] == '.') {
                decimal = true
                index++
                if (index >= text.length || !text[index].isDigit()) fail("invalid number")
                while (index < text.length && text[index].isDigit()) index++
            }
            if (index < text.length && (text[index] == 'e' || text[index] == 'E')) {
                decimal = true
                index++
                if (index < text.length && (text[index] == '+' || text[index] == '-')) index++
                if (index >= text.length || !text[index].isDigit()) fail("invalid number")
                while (index < text.length && text[index].isDigit()) index++
            }

            val raw = text.substring(start, index)
            return if (decimal) {
                raw.toDoubleOrNull() ?: fail("invalid number")
            } else {
                raw.toLongOrNull() ?: fail("invalid number")
            }
        }

        private fun skipWhitespace() {
            while (index < text.length && text[index].isWhitespace()) index++
        }

        private fun expect(expected: Char) {
            if (index >= text.length || text[index] != expected) fail("expected '$expected'")
            index++
        }

        private fun peek(): Char {
            if (index >= text.length) fail("unexpected end of input")
            return text[index]
        }

        private fun fail(message: String): Nothing =
            throw IllegalArgumentException("invalid JSON at position $index: $message")
    }
}
