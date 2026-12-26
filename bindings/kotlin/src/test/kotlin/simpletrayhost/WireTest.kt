package simpletrayhost

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith

class WireTest {

    @Test
    fun encodesFlatObjectAndEscapesStrings() {
        val json = Wire.encode(
            linkedMapOf(
                "type" to "notify",
                "id" to "n1",
                "body" to "line\n\"quoted\"\\path",
                "timeout" to 5000,
                "expireAfter" to 60000,
                "checked" to true,
                "icon" to null,
            ),
        )

        assertEquals(
            """{"type":"notify","id":"n1","body":"line\n\"quoted\"\\path","timeout":5000,"expireAfter":60000,"checked":true}""",
            json,
        )
    }

    @Test
    fun decodesReady() {
        assertEquals(
            TrayHost.Event.Ready(123L, 3),
            Wire.decode("""{"type":"ready","pid":123,"protocol":3}"""),
        )
    }

    @Test
    fun decodesClickWithAndWithoutChecked() {
        assertEquals(
            TrayHost.Event.Click("auto-start", true),
            Wire.decode("""{"type":"click","id":"auto-start","checked":true}"""),
        )
        assertEquals(
            TrayHost.Event.Click("quit", null),
            Wire.decode("""{"type":"click","id":"quit"}"""),
        )
    }

    @Test
    fun decodesAckAndError() {
        assertEquals(
            TrayHost.Event.Ack("update", "status"),
            Wire.decode("""{"type":"ack","ref":"update","id":"status"}"""),
        )
        assertEquals(
            TrayHost.Event.TrayError("ITEM_NOT_FOUND", "item not found: status", false),
            Wire.decode(
                """{"type":"error","code":"ITEM_NOT_FOUND","message":"item not found: status","fatal":false}""",
            ),
        )
    }

    @Test
    fun decodesUnicodeEscapes() {
        assertEquals(
            TrayHost.Event.TrayError("X", "中文", true),
            Wire.decode("""{"type":"error","code":"X","message":"\u4e2d\u6587","fatal":true}"""),
        )
    }

    @Test
    fun unknownTypeBecomesUnknown() {
        val raw = """{"type":"future","x":1}"""
        assertEquals(TrayHost.Event.Unknown(raw), Wire.decode(raw))
    }

    @Test
    fun rejectsMalformedJson() {
        assertFailsWith<IllegalArgumentException> { Wire.decode("{") }
        assertFailsWith<IllegalArgumentException> { Wire.decode("""{"type":"ready",}""") }
    }
}
