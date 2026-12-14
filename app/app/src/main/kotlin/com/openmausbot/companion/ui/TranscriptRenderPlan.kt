package com.openmausbot.companion.ui

internal data class VisibleChatRow(val index: Int, val key: String, val showLabel: Boolean)
internal data class TranscriptRenderPlan(val rows: List<VisibleChatRow>, val lastUserText: String?)

/** One walk over history, even when lots of tool frames sit between visible replies. */
internal fun planTranscript(messages: List<BotMessage>): TranscriptRenderPlan {
    val occurrences = mutableMapOf<String, Int>()
    val rows = mutableListOf<VisibleChatRow>()
    var previousWasUser = true
    var lastUserText: String? = null
    messages.forEachIndexed { index, message ->
        if (message.fromUser) lastUserText = message.text
        when (message.kind) {
            "tool", "thought", "todo", "changes" -> Unit
            else -> {
                val key = if (message.id.isBlank()) "anonymous:$index" else {
                    val count = occurrences.getOrDefault(message.id, 0)
                    occurrences[message.id] = count + 1
                    "message:$count:${message.id}"
                }
                rows.add(VisibleChatRow(index, key, !message.fromUser && previousWasUser))
                previousWasUser = message.fromUser
            }
        }
    }
    return TranscriptRenderPlan(rows, lastUserText)
}
