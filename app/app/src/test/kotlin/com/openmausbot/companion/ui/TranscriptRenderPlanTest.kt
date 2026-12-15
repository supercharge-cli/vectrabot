package com.openmausbot.companion.ui

import kotlin.test.Test
import kotlin.test.assertEquals

class TranscriptRenderPlanTest {
    private fun m(id: String, kind: String = "text", role: String = "bot") = BotMessage(
        id, "t", role, kind, 0L, id, false, 0, "", "", null, null, emptyList(), emptyList(),
    )

    @Test
    fun hiddenFramesDoNotChangeGroupingOrStableTail() {
        val initial = listOf(m("question", role = "user"), m("tool", kind = "tool"), m("answer"), m("follow-up"))
        val base = planTranscript(initial)
        assertEquals(listOf(0, 2, 3), base.rows.map { it.index })
        assertEquals(listOf(false, true, false), base.rows.map { it.showLabel })
        assertEquals("question", base.lastUserText)
        val expanded = planTranscript(listOf(m("older")) + initial + m("hidden-tail", kind = "thought"))
        assertEquals(base.rows.map { it.key }, expanded.rows.drop(1).map { it.key })
    }

    @Test
    fun duplicatedMessageIdsStillHaveUniqueListKeys() {
        val plan = planTranscript(listOf(m("same"), m("same"), m("same", kind = "todo")))
        assertEquals(2, plan.rows.map { it.key }.toSet().size)
    }
}
