package com.openmausbot.companion.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.offset
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.window.DialogProperties
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.ui.draw.scale
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Build
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Create
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowLeft
import androidx.compose.material.icons.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.List
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Send
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.produceState
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.structuralEqualityPolicy
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject


/** The chat with one bot's thread: messages, agent requests and the composer. */
@Composable
internal fun BotChatPane(state: BotsState, onProviders: () -> Unit, onNotice: (String) -> Unit) {
    val scope = rememberCoroutineScope()
    val client = state.client
    val tid = state.threadId
    val bot = state.bot ?: return
    val list = rememberLazyListState()
    val messages = state.thread()
    val transcript by remember(tid, messages) {
        derivedStateOf(structuralEqualityPolicy()) { planTranscript(messages) }
    }
    val olderButton = state.hasMore[tid] == true
    val session = state.session
    var initialScroll by remember(tid) { mutableStateOf(true) }
    var loadingOlder by remember { mutableStateOf(false) }
    var browserUrl by remember { mutableStateOf<String?>(null) }
    fun act(block: suspend () -> Unit) = scope.launch {
        try { block() } catch (e: CancellationException) { throw e } catch (e: Exception) { onNotice(e.message ?: "Request failed") }
    }
    LaunchedEffect(tid) {
        if (tid.isBlank()) return@LaunchedEffect
        if (state.messages[tid] == null) {
            val cached = withContext(Dispatchers.IO) { state.cache?.read(tid) }
            if (cached != null && state.messages[tid] == null) state.loaded(tid, cached, persist = false)
            runCatching { state.loaded(tid, withContext(Dispatchers.IO) { client.messages(tid) }) }
                .onFailure { if (state.messages[tid] == null) onNotice(it.message ?: "Couldn't load the thread") }
        }
        runCatching { val s = withContext(Dispatchers.IO) { client.open(tid) }; state.sessions[tid] = s }
    }
    LaunchedEffect(tid, transcript.rows.lastOrNull()?.key) {
        if (transcript.rows.isEmpty()) return@LaunchedEffect
        val target = transcript.rows.lastIndex + if (olderButton) 1 else 0
        if (initialScroll) {
            list.scrollToItem(target)
            initialScroll = false
        } else {
            val layout = list.layoutInfo
            val lastVisible = layout.visibleItemsInfo.lastOrNull()?.index ?: -1
            if (!list.canScrollForward || lastVisible >= layout.totalItemsCount - 3) {
                list.animateScrollToItem(target)
            }
        }
    }

    Column(Modifier.fillMaxSize()) {
        browserUrl?.let { url -> InAppBrowserDialog(url, onDismiss = { browserUrl = null }) }
        LazyColumn(state = list, modifier = Modifier.weight(1f).fillMaxWidth().testTag("chat-log"), contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 14.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (olderButton) item(key = "load-earlier") {
                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                    QuietButton(if (loadingOlder) "Loading…" else "Load earlier messages") {
                        if (!loadingOlder) { loadingOlder = true; act { try { state.loaded(tid, withContext(Dispatchers.IO) { client.messages(tid, before = messages.firstOrNull()?.id) }, older = true) } finally { loadingOlder = false } } }
                    }
                }
            }
            if (transcript.rows.isEmpty()) item(key = "empty-chat") { EmptyChat(bot) }
            items(transcript.rows.size, key = { transcript.rows[it].key }) { slot ->
                val row = transcript.rows[slot]
                val m = messages.getOrNull(row.index) ?: return@items
                MessageView(m, bot, row.showLabel, client, messages, row.index, last = row.index == messages.lastIndex, state = state,
                    onRespond = { req, answer -> act { withContext(Dispatchers.IO) { client.respond(tid, req.id, answer) } } },
                    onRetry = { text -> act { withContext(Dispatchers.IO) { client.send(bot.id, tid, text) } } },
                    onProviders = onProviders,
                    lastUserText = transcript.lastUserText,
                    onLink = { browserUrl = it },
                )
            }
            val streaming = messages.lastOrNull()?.let { !it.fromUser && it.kind == "text" } == true
            if (session.busy && !streaming) item(key = "working-status") {
                WorkingRow(bot, messages)
            }
            // A job on its own lane: surfaced without blocking the composer.
            if (!session.busy && session.job.isNotBlank()) item(key = "job-status") {
                WorkingRow(bot, messages, label = "${bot.name} is working on the job — ask me anything meanwhile")
            }
        }
        Composer(state, session, onSend = { text ->
            act {
                val clientId = java.util.UUID.randomUUID().toString()
                state.inFlight[clientId] = System.currentTimeMillis()
                try {
                    withContext(Dispatchers.IO) { client.send(bot.id, tid, text, clientId) }
                } catch (e: Throwable) {
                    state.inFlight.remove(clientId)
                    throw e
                }
            }
        },
            onStop = { act { withContext(Dispatchers.IO) { client.interrupt(bot.id, tid) } } },
            onOption = { id, value -> act { withContext(Dispatchers.IO) { client.setOption(tid, id, value) }?.let { state.sessions[tid] = it } } },
        )
    }
}

private fun <T> androidx.compose.foundation.lazy.LazyListScope.itemsIndexed(items: List<T>, content: @Composable (Int, T) -> Unit) =
    items(items.size) { i -> content(i, items[i]) }

@Composable
private fun EmptyChat(bot: Bot) {
    Column(Modifier.fillMaxWidth().padding(top = 64.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
        BotFace(bot, 56.dp)
        Text(bot.name, fontWeight = FontWeight.SemiBold, fontSize = 17.sp, color = Vx.text)
        Text(bot.description.ifBlank { bot.title.ifBlank { "Ask it to build, fix or run something in this workspace." } }, color = Vx.text2, fontSize = 14.sp)
    }
}

/** A user message with @Name tags drawn as the agent's colour dot plus its
 *  name, so a tag reads as that agent rather than as raw text. */
@Composable
private fun UserText(text: String, bots: List<Bot>) {
    val ordered = remember(bots) { bots.sortedByDescending { it.name.length } }
    val spans = remember(text, ordered) { tagSpans(text, ordered) }
    if (spans.isEmpty()) {
        Text(text, color = Color.White, fontSize = 15.sp, lineHeight = 21.sp)
        return
    }
    FlowRow(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        var at = 0
        spans.forEach { span ->
            if (span.start > at) Text(text.substring(at, span.start), color = Color.White, fontSize = 15.sp, lineHeight = 21.sp)
            Row(Modifier.padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(8.dp).clip(CircleShape).background(parseHex(span.color, Color.White)))
                Text(span.name, color = Color.White, fontSize = 15.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(start = 4.dp))
            }
            at = span.end
        }
        if (at < text.length) Text(text.substring(at), color = Color.White, fontSize = 15.sp, lineHeight = 21.sp)
    }
}

private data class TagSpan(val start: Int, val end: Int, val name: String, val color: String)

/** Finds @Name tags for the given agents, longest name first so a shorter
 *  name cannot swallow the start of a longer one. */
private fun tagSpans(text: String, bots: List<Bot>): List<TagSpan> {
    val out = mutableListOf<TagSpan>()
    var i = 0
    while (i < text.length) {
        val at = text[i]
        if (at == '@' && (i == 0 || text[i - 1].isWhitespace())) {
            val rest = text.substring(i + 1)
            val bot = bots.firstOrNull { b -> b.name.isNotBlank() && rest.startsWith(b.name, ignoreCase = true) }
            if (bot != null) {
                val end = i + 1 + bot.name.length
                val after = text.getOrNull(end)
                if (after == null || !after.isLetterOrDigit()) {
                    out += TagSpan(i, end, bot.name, bot.color)
                    i = end
                    continue
                }
            }
        }
        i++
    }
    return out
}

@Composable
private fun WorkingRow(bot: Bot, messages: List<BotMessage>, label: String? = null) {
    val pulse = rememberInfiniteTransition(label = "work")
    val scale by pulse.animateFloat(0.86f, 1f, infiniteRepeatable(tween(700), RepeatMode.Reverse), label = "work-scale")
    Row(Modifier.padding(start = 4.dp, top = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        BotFace(bot, 22.dp, modifier = Modifier.scale(scale))
        Text(label ?: activityLine(messages, bot), color = Vx.text2, fontSize = 14.sp)
    }
}

private fun activityLine(messages: List<BotMessage>, bot: Bot): String = "${bot.name} is working"

private fun lastTextInTurn(messages: List<BotMessage>, index: Int): Int {
    val (start, end) = turnBounds(messages, index)
    for (n in end downTo start) if (messages[n].kind == "text" && !messages[n].fromUser) return n
    return -1
}

private fun turnBounds(messages: List<BotMessage>, index: Int): Pair<Int, Int> {
    var start = index
    while (start > 0 && !messages[start - 1].fromUser) start--
    var end = index
    while (end + 1 < messages.size && !messages[end + 1].fromUser) end++
    return start to end
}

private fun turnTools(messages: List<BotMessage>, index: Int): List<ToolCall> {
    val (start, end) = turnBounds(messages, index)
    return (start..end).mapNotNull { messages[it].tool }
}

@Composable
private fun MessageView(
    m: BotMessage, bot: Bot, showLabel: Boolean, client: BotsClient, messages: List<BotMessage>, index: Int, last: Boolean, state: BotsState,
    onRespond: (AgentRequest, JSONObject) -> Unit, onRetry: (String) -> Unit, onProviders: () -> Unit, lastUserText: String?, onLink: (String) -> Unit,
) {
    if (m.fromUser) {
        Column(Modifier.fillMaxWidth().padding(top = 8.dp), horizontalAlignment = Alignment.End) {
            Box(Modifier.widthIn(max = 300.dp).clip(RoundedCornerShape(18.dp, 18.dp, 6.dp, 18.dp)).background(Vx.accent).padding(horizontal = 14.dp, vertical = 10.dp)) {
                SelectionContainer { UserText(m.text, state.bots) }
            }
            Row(Modifier.padding(top = 3.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                Text(clockTime(m.at), color = Vx.text3, fontSize = 11.sp)
                val receipt = when {
                    m.clientId.isNotBlank() && m.clientId in state.inFlight -> DeliveryReceipt.Sending
                    messages.drop(index + 1).any { !it.fromUser } -> DeliveryReceipt.Seen
                    else -> DeliveryReceipt.Sent
                }
                val label = when (receipt) {
                    DeliveryReceipt.Sending -> "Sending…"
                    DeliveryReceipt.Sent -> "Sent"
                    DeliveryReceipt.Seen -> "Seen"
                }
                Text(label, color = Vx.text3, fontSize = 10.sp)
            }
        }
        return
    }
    Column(Modifier.fillMaxWidth()) {
        if (showLabel) Row(Modifier.padding(top = 8.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            BotFace(bot, 18.dp)
            Text(bot.name, color = Vx.text2, fontSize = 12.sp, fontWeight = FontWeight.Medium)
            Text(clockTime(m.at), color = Vx.text3, fontSize = 11.sp)
        }
        when (m.kind) {
            "text" -> Box(Modifier.widthIn(max = 340.dp).clip(RoundedCornerShape(6.dp, 18.dp, 18.dp, 18.dp)).background(Vx.raised).padding(horizontal = 14.dp, vertical = 10.dp)) {
                val shots = chatShots(m.text, messages, index)
                val plain = m.text.replace(Regex("!\\[[^\\]]*\\]\\([^)\\s]+\\)"), "").trim()
                val pictures = shots.map { ChatShot.File(it) }
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    // Not wrapped in SelectionContainer: it claims tap gestures and
                    // swallows link clicks, which is the whole point of rendering them.
                    if (plain.isNotBlank()) MarkdownText(plain, openLink = onLink)
                    ShotFan(client, pictures)
                    if (plain.isBlank() && pictures.isEmpty()) MarkdownText(m.text, openLink = onLink)
                }
            }
            "tool", "thought", "todo", "changes" -> Unit
            "request" -> m.request?.let { RequestCardView(it, onRespond) }
            "consultation" -> Collapsible(m.text.substringBefore('\n'), Icons.Default.Info) {
                Text(m.text.substringAfter('\n'), color = Vx.text, fontSize = 14.sp)
            }
            "notice" -> NoticeView(m, last, onRetry = { lastUserText?.let(onRetry) }, onProviders = onProviders)
            else -> Text(m.text, color = Vx.text2)
        }
    }
}

@Composable
private fun NoticeView(m: BotMessage, last: Boolean, onRetry: () -> Unit, onProviders: () -> Unit) {
    if (!m.error) {
        Text(m.text, color = Vx.text3, fontSize = 12.sp, modifier = Modifier.padding(start = 4.dp, top = 2.dp))
        return
    }
    Column(Modifier.fillMaxWidth().clip(Vx.card).background(Vx.badSoft).border(1.dp, Vx.bad.copy(alpha = 0.3f), Vx.card).padding(12.dp).testTag("error-notice"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(Icons.Default.Warning, null, tint = Vx.bad, modifier = Modifier.size(16.dp))
            Text(m.text, color = Vx.text, fontSize = 13.sp, lineHeight = 18.sp)
        }
        if (last) Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (m.action == "providers" || m.action == "model") PrimaryButton(errorActionLabel(m.action) ?: "Fix", onClick = onProviders)
            QuietButton("Retry", Icons.Default.Refresh, onClick = onRetry)
        }
    }
}

@Composable
private fun Collapsible(title: String, icon: ImageVector, initiallyOpen: Boolean = false, trailing: @Composable () -> Unit = {}, body: @Composable () -> Unit) {
    var open by rememberSaveable(title) { mutableStateOf(initiallyOpen) }
    Column(Modifier.fillMaxWidth().clip(Vx.card).border(Vx.border, Vx.card).background(Vx.panel).animateContentSize()) {
        Row(Modifier.fillMaxWidth().clickable { open = !open }.padding(horizontal = 12.dp, vertical = 9.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(icon, null, tint = Vx.text3, modifier = Modifier.size(15.dp))
            Text(title, color = Vx.text, fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            trailing()
            Icon(if (open) Icons.Default.KeyboardArrowDown else Icons.Default.KeyboardArrowRight, null, tint = Vx.text3, modifier = Modifier.size(16.dp))
        }
        if (open) Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { body() }
    }
}

private fun toolIcon(kind: String): ImageVector = when (kind) {
    "edit", "delete", "move" -> Icons.Default.Edit
    "read", "search" -> Icons.Default.Search
    "execute" -> Icons.Default.PlayArrow
    "think" -> Icons.Default.Info
    else -> Icons.Default.Build
}

@Composable
private fun ChatImageView(client: BotsClient?, id: String) {
    val bitmap by produceState<androidx.compose.ui.graphics.ImageBitmap?>(null, id, client) {
        if (client == null || id.isBlank()) return@produceState
        value = withContext(Dispatchers.IO) {
            runCatching {
                val bytes = client.bytes("/v1/chat-images/" + java.net.URLEncoder.encode(id, "UTF-8"))
                android.graphics.BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
            }.getOrNull()
        }
    }
    val shown = bitmap
    if (shown != null) Image(shown, contentDescription = "Image from the bot", contentScale = ContentScale.Crop, modifier = Modifier.width(240.dp).height(150.dp).clip(Vx.small))
    else Text("Image", color = Vx.text3, fontSize = 12.sp)
}

@Composable
internal fun ToolCardView(t: ToolCall, client: BotsClient? = null) {
    val title = t.title.replace(Regex("/home/user/\\.supercharge/\\S*/([^/\\s]+)"), "$1").replace("/home/user/workspace/", "")
    val running = t.status == "pending" || t.status == "in_progress"
    Collapsible(title, toolIcon(t.kind), initiallyOpen = t.diffs.isNotEmpty() || t.images.isNotEmpty(), trailing = {
        if (t.diffs.isNotEmpty()) Tag("${t.diffs.size} file" + if (t.diffs.size > 1) "s" else "")
        when {
            running -> CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = Vx.text3)
            t.status == "failed" -> Icon(Icons.Default.Close, null, tint = Vx.bad, modifier = Modifier.size(14.dp))
            else -> Icon(Icons.Default.Check, null, tint = Vx.ok, modifier = Modifier.size(14.dp))
        }
    }) {
        t.images.forEach { image -> ChatImageView(client, image.id) }
        if (client != null) imagePaths(t.output).forEach { WorkspaceShot(client, it) }
        t.diffs.forEach { DiffView(it) }
        val out = if (t.output.isBlank()) "" else toolSummary(t.output)
        if (out.isNotBlank() && (t.diffs.isEmpty() || t.status == "failed")) Mono(out, if (t.status == "failed") Vx.bad else Vx.text2)
        if (t.diffs.isEmpty() && out.isBlank()) Text(if (running) "Running…" else "No output.", color = Vx.text3, fontSize = 12.sp)
    }
}

@Composable
private fun DiffView(d: ToolDiff) {
    val lines = remember(d) { lineDiff(d.oldText, d.newText) }
    val add = lines.count { it.first == '+' }; val del = lines.count { it.first == '-' }
    Column(Modifier.fillMaxWidth().clip(Vx.small).border(Vx.border, Vx.small)) {
        Row(Modifier.fillMaxWidth().background(Vx.raised).padding(horizontal = 10.dp, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(shortPath(d.path), color = Vx.text2, fontSize = 12.sp, fontFamily = FontFamily.Monospace, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            Text("+$add", color = Vx.ok, fontSize = 12.sp, fontFamily = FontFamily.Monospace)
            Text("−$del", color = Vx.bad, fontSize = 12.sp, fontFamily = FontFamily.Monospace)
        }
        Column(Modifier.heightIn(max = 260.dp).verticalScroll(rememberScrollState()).horizontalScroll(rememberScrollState())) {
            lines.take(400).forEach { (k, text) ->
                Text("$k ${text}", fontFamily = FontFamily.Monospace, fontSize = 12.sp, lineHeight = 17.sp, softWrap = false,
                    color = when (k) { '+' -> Vx.text; '-' -> Vx.text2; else -> Vx.text3 },
                    modifier = Modifier.background(when (k) { '+' -> Vx.add; '-' -> Vx.del; else -> Color.Transparent }).padding(horizontal = 10.dp))
            }
        }
    }
}

@Composable
private fun Mono(text: String, color: Color = Vx.text2) {
    Box(Modifier.fillMaxWidth().clip(Vx.small).background(Vx.bg).border(Vx.border, Vx.small).heightIn(max = 220.dp).verticalScroll(rememberScrollState()).padding(10.dp)) {
        SelectionContainer { Text(text.take(6000), fontFamily = FontFamily.Monospace, fontSize = 12.sp, lineHeight = 17.sp, color = color) }
    }
}

@Composable
private fun PlanStepsCard(entries: List<PlanStep>) {
    val done = entries.count { it.status == "completed" }
    Collapsible("Plan · $done of ${entries.size} done", Icons.Default.List, initiallyOpen = true) {
        entries.forEach { e ->
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                when (e.status) {
                    "completed" -> Icon(Icons.Default.CheckCircle, null, tint = Vx.ok, modifier = Modifier.size(14.dp))
                    "in_progress" -> CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = Vx.warn)
                    else -> Box(Modifier.size(12.dp).border(1.dp, Vx.text3, CircleShape))
                }
                Text(e.content, color = if (e.status == "completed") Vx.text3 else Vx.text, fontSize = 13.sp)
            }
        }
    }
}

@Composable
private fun ChangesCard(changes: List<FileChange>, client: BotsClient) {
    Collapsible("Changed ${changes.size} file" + if (changes.size != 1) "s" else "", Icons.Default.Create, initiallyOpen = true) {
        changes.forEach { c ->
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(c.path, color = Vx.text2, fontFamily = FontFamily.Monospace, fontSize = 12.sp, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Tag(c.kind, when (c.kind) { "added" -> Vx.ok; "deleted" -> Vx.bad; else -> Vx.text3 })
                }
                workspaceImage(c.path)?.let { WorkspaceShot(client, it) }
            }
        }
    }
}

private val shotMarkdown = Regex("!\\[([^\\]]*)\\]\\(([^)\\s]+)\\)")
private val shotPath = Regex("""(?:^|[\s"'`(])((?:/home/user/workspace/)?\.?[\w./-]+\.(?:png|jpe?g|gif|webp))""", RegexOption.IGNORE_CASE)

private fun workspaceImage(src: String): String? {
    var path = src.trim().removePrefix("file://")
    if (path.startsWith("/home/user/workspace/")) path = path.removePrefix("/home/user/workspace/")
    if (path.startsWith("http", true) || path.startsWith("data:", true) || path.contains("..")) return null
    if (!path.matches(Regex(""".*\.(png|jpe?g|gif|webp)$""", RegexOption.IGNORE_CASE))) return null
    return path.removePrefix("./")
}

private fun imagePaths(text: String): List<String> = shotPath.findAll(text).mapNotNull { workspaceImage(it.groupValues[1]) }.distinct().toList()

private fun chatShots(text: String, messages: List<BotMessage>, index: Int): List<String> {
    val direct = shotMarkdown.findAll(text).mapNotNull { workspaceImage(it.groupValues[2]) }.toList()
    if (direct.isNotEmpty()) return direct
    if (!shotMarkdown.containsMatchIn(text)) return emptyList()
    val near = messages.subList((index - 2).coerceAtLeast(0), (index + 3).coerceAtMost(messages.size))
    return near.flatMap { message -> message.changes.mapNotNull { workspaceImage(it.path) } + imagePaths(message.text + "\n" + (message.tool?.output ?: "")) }.distinct()
}

private sealed class ChatShot {
    data class File(val path: String) : ChatShot()
    data class Hosted(val id: String) : ChatShot()
}

@Composable
private fun ShotFan(client: BotsClient, shots: List<ChatShot>) {
    if (shots.isEmpty()) return
    var open by remember { mutableStateOf<Int?>(null) }
    Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.padding(top = 4.dp)) {
        Box(Modifier.width(220.dp).height(150.dp).clickable { open = 0 }) {
            shots.take(3).indices.reversed().forEach { i ->
                val shot = shots[i]
                ShotThumb(client, shot, Modifier
                    .align(Alignment.CenterStart)
                    .offset(x = (i * 26).dp)
                    .rotate(if (i == 0) -7f else 6f * i)
                    .size(if (i == 0) 168.dp else 150.dp, if (i == 0) 118.dp else 104.dp)
                    .clip(RoundedCornerShape(14.dp))
                    .border(1.dp, Color.White.copy(alpha = 0.16f), RoundedCornerShape(14.dp)))
            }
        }
        Text("${shots.size} image" + if (shots.size == 1) "" else "s", color = Vx.text3, fontSize = 13.sp, modifier = Modifier.padding(top = 6.dp))
    }
    open?.let { start -> ShotViewer(client, shots, start) { open = null } }
}

@Composable
private fun ShotViewer(client: BotsClient, shots: List<ChatShot>, start: Int, onClose: () -> Unit) {
    val scroll = rememberScrollState()
    val scope = rememberCoroutineScope()
    var page by remember { mutableIntStateOf(start) }
    var pageWidth by remember { mutableIntStateOf(1) }
    Dialog(onDismissRequest = onClose, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Column(Modifier.fillMaxSize().background(Color.Black)) {
            Row(Modifier.fillMaxWidth().padding(16.dp), horizontalArrangement = Arrangement.SpaceBetween) {
                QuietIcon(Icons.Default.Close, onClose)
            }
            BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
                pageWidth = constraints.maxWidth.coerceAtLeast(1)
                val width = maxWidth
                LaunchedEffect(pageWidth) { scroll.scrollTo(start * pageWidth) }
                Row(Modifier.fillMaxSize().horizontalScroll(scroll)) {
                    shots.forEach { shot ->
                        Box(Modifier.width(width).fillMaxHeight(), contentAlignment = Alignment.Center) {
                            ShotImage(client, shot, Modifier.fillMaxWidth().padding(horizontal = 12.dp), ContentScale.Fit)
                        }
                    }
                }
                LaunchedEffect(scroll.value, constraints.maxWidth) {
                    val w = constraints.maxWidth.coerceAtLeast(1)
                    page = (scroll.value / w).coerceIn(0, shots.lastIndex)
                }
                Row(Modifier.align(Alignment.Center).fillMaxWidth().padding(horizontal = 8.dp), horizontalArrangement = Arrangement.SpaceBetween) {
                    QuietIcon(Icons.Default.KeyboardArrowLeft, { scope.launch { scroll.animateScrollTo(((page - 1).coerceAtLeast(0)) * pageWidth) } })
                    QuietIcon(Icons.Default.KeyboardArrowRight, { scope.launch { scroll.animateScrollTo(((page + 1).coerceAtMost(shots.lastIndex)) * pageWidth) } })
                }
            }
            Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(16.dp), horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterHorizontally)) {
                shots.forEachIndexed { i, shot ->
                    ShotThumb(client, shot, Modifier.size(64.dp).clip(RoundedCornerShape(10.dp)).border(2.dp, if (i == page) Color.White else Color.Transparent, RoundedCornerShape(10.dp)).clickable { scope.launch { scroll.animateScrollTo(i * pageWidth) } })
                }
            }
        }
    }
}

@Composable
private fun QuietIcon(icon: ImageVector, onClick: () -> Unit) {
    Box(Modifier.size(44.dp).clip(CircleShape).background(Color(0xFF2A2A2E)).clickable(onClick = onClick), contentAlignment = Alignment.Center) {
        Icon(icon, null, tint = Color.White)
    }
}

@Composable
private fun ShotThumb(client: BotsClient, shot: ChatShot, modifier: Modifier) {
    ShotImage(client, shot, modifier, ContentScale.Crop)
}

@Composable
private fun ShotImage(client: BotsClient, shot: ChatShot, modifier: Modifier, scale: ContentScale) {
    val key = when (shot) { is ChatShot.File -> shot.path; is ChatShot.Hosted -> shot.id }
    val bitmap by produceState<androidx.compose.ui.graphics.ImageBitmap?>(null, key) {
        value = withContext(Dispatchers.IO) {
            runCatching {
                val bytes = when (shot) {
                    is ChatShot.File -> client.bytes("/v1/files?path=" + java.net.URLEncoder.encode(shot.path, "UTF-8"))
                    is ChatShot.Hosted -> client.bytes("/v1/chat-images/" + java.net.URLEncoder.encode(shot.id, "UTF-8"))
                }
                if (bytes.size <= 32) null else android.graphics.BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
            }.getOrNull()
        }
    }
    bitmap?.let { Image(it, contentDescription = "Screenshot", contentScale = scale, modifier = modifier) }
}

@Composable
private fun WorkspaceShot(client: BotsClient, path: String) {
    val bitmap by produceState<androidx.compose.ui.graphics.ImageBitmap?>(null, path) {
        value = withContext(Dispatchers.IO) {
            runCatching {
                val bytes = client.bytes("/v1/files?path=" + java.net.URLEncoder.encode(path, "UTF-8"))
                if (bytes.size <= 32) null else android.graphics.BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
            }.getOrNull()
        }
    }
    bitmap?.let { Image(it, contentDescription = "Screenshot", contentScale = ContentScale.Crop, modifier = Modifier.width(240.dp).height(150.dp).clip(Vx.small)) }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RequestCardView(r: AgentRequest, onRespond: (AgentRequest, JSONObject) -> Unit) {
    val pending = r.state == "pending"
    var sent by remember(r.id) { mutableStateOf(false) }
    val enabled = pending && !sent
    fun send(answer: JSONObject) { sent = true; onRespond(r, answer) }
    val accent = if (pending) Vx.accent.copy(alpha = 0.5f) else Vx.line
    Column(Modifier.fillMaxWidth().clip(Vx.card).border(1.dp, accent, Vx.card).background(Vx.panel).padding(12.dp).testTag("request-${r.type}"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(when (r.type) { "permission" -> Icons.Default.Lock; "plan" -> Icons.Default.List; else -> Icons.Default.Info }, null, tint = Vx.text2, modifier = Modifier.size(15.dp))
            Text(when (r.type) { "permission" -> "Permission needed"; "plan" -> "Plan ready for review"; else -> "Questions" }, color = Vx.text, fontWeight = FontWeight.SemiBold, fontSize = 13.sp, modifier = Modifier.weight(1f))
            if (pending) Tag("Waiting for you", Vx.warn)
        }
        when (r.type) {
            "permission" -> {
                if (r.title.isNotBlank()) Text(r.title.replace("/home/user/workspace/", ""), color = Vx.text2, fontSize = 13.sp, fontFamily = FontFamily.Monospace)
                if (enabled) FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    r.options.forEach { o ->
                        val allow = o.kind.startsWith("allow")
                        if (allow && o.kind == "allow_once") PrimaryButton(o.name) { send(Answers.permission(o.id)) }
                        else QuietButton(o.name, danger = o.kind.startsWith("reject")) { send(Answers.permission(o.id)) }
                    }
                }
            }
            "plan" -> {
                Box(Modifier.fillMaxWidth().clip(Vx.small).background(Vx.bg).border(Vx.border, Vx.small).padding(12.dp)) { MarkdownText(r.plan) }
                if (enabled) {
                    var revising by remember { mutableStateOf(false) }
                    var feedback by remember { mutableStateOf("") }
                    if (revising) OutlinedTextField(feedback, { feedback = it }, placeholder = { Text("What should change?") }, modifier = Modifier.fillMaxWidth(), minLines = 2)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                        PrimaryButton("Approve and run") { send(Answers.planApproved()) }
                        QuietButton(if (revising) "Send feedback" else "Revise") { if (revising && feedback.isNotBlank()) send(Answers.planRevise(feedback.trim())) else revising = true }
                        Spacer(Modifier.weight(1f))
                        QuietButton("Reject", danger = true) { send(Answers.planRejected()) }
                    }
                }
            }
            else -> {
                val picked = remember(r.id) { mutableStateMapOf<String, List<String>>() }
                r.questions.forEach { q ->
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (q.header.isNotBlank()) Text(q.header.uppercase(), color = Vx.text3, fontSize = 11.sp, fontWeight = FontWeight.Medium)
                        Text(q.question, color = Vx.text, fontSize = 14.sp)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            q.options.forEach { o ->
                                val on = picked[q.question]?.contains(o.label) == true
                                ChoiceChip(o.label, on, enabled) {
                                    val cur = picked[q.question].orEmpty()
                                    picked[q.question] = if (q.multiSelect) (if (on) cur - o.label else cur + o.label) else listOf(o.label)
                                }
                            }
                        }
                    }
                }
                if (enabled) Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    PrimaryButton("Submit", enabled = picked.values.any { it.isNotEmpty() }) { send(Answers.questions("accepted", picked.toMap())) }
                    if (r.mode == "plan") QuietButton("Chat about this") { send(Answers.questions("chat_about_this", picked.toMap())) }
                    Spacer(Modifier.weight(1f))
                    if (r.mode == "plan") QuietButton("Skip") { send(Answers.questions("skip_interview", picked.toMap())) }
                    else QuietButton("Dismiss") { send(Answers.cancelled()) }
                }
            }
        }
        if (!pending) Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Icon(if (r.state == "answered") Icons.Default.Check else Icons.Default.Close, null, tint = if (r.state == "answered") Vx.ok else Vx.text3, modifier = Modifier.size(13.dp))
            Text(answerLabel(r), color = Vx.text3, fontSize = 12.sp)
        }
    }
}

private fun answerLabel(r: AgentRequest): String {
    if (r.state != "answered") return "Cancelled"
    val a = runCatching { JSONObject(r.answer) }.getOrNull() ?: return "Answered"
    a.optString("optionId").takeIf { it.isNotBlank() }?.let { id -> return r.options.firstOrNull { it.id == id }?.name ?: id }
    return when (a.optString("outcome")) {
        "approved" -> "Approved"
        "abandoned" -> "Rejected"
        "cancelled" -> if (a.optString("feedback").isNotBlank()) "Sent back: ${a.optString("feedback")}" else "Dismissed"
        "accepted" -> a.optJSONObject("answers")?.let { o -> o.keys().asSequence().joinToString(" · ") { k -> o.optJSONArray(k)?.let { arr -> (0 until arr.length()).joinToString(", ") { arr.optString(it) } } ?: o.optString(k) } } ?: "Answered"
        "chat_about_this" -> "Chatting about it"
        "skip_interview" -> "Skipped"
        else -> "Answered"
    }
}

@Composable
private fun Composer(state: BotsState, session: SessionInfo, onSend: (String) -> Unit, onStop: () -> Unit, onOption: (String, String) -> Unit) {
    var field by rememberSaveable(state.threadId, stateSaver = TextFieldValue.Saver) { mutableStateOf(TextFieldValue("")) }
    val draft = field.text
    val cursor = field.selection.start
    val prefix = draft.take(cursor)
    val at = prefix.lastIndexOf('@')
    val query = if (at >= 0 && (at == 0 || prefix[at - 1].isWhitespace()) && field.selection.collapsed)
        prefix.substring(at + 1).takeIf { it.none { ch -> ch in "{}\n" } && it.length <= 80 } else null
    var mentions by remember(state.threadId) { mutableStateOf(emptyList<BotsClient.Mention>()) }
    var failed by remember(state.threadId) { mutableStateOf(false) }
    LaunchedEffect(state.threadId, query != null) {
        if (query != null) {
            failed = false
            try { mentions = withContext(Dispatchers.IO) { state.client.mentions() } }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { failed = true; mentions = emptyList() }
        }
    }
    val slash = draft.startsWith("/") && ' ' !in draft
    val commands = if (slash) session.commands.filter { it.name.startsWith(draft.drop(1), ignoreCase = true) }.take(8) else emptyList()
    Column(Modifier.fillMaxWidth().background(Vx.bg).padding(start = 12.dp, end = 12.dp, bottom = 10.dp, top = 4.dp)) {
        if (query != null) {
            val rows = mentions.filter { (it.kind != "Bot" || it.id != state.botId) &&
                (it.name.contains(query, true) || it.kind.contains(query, true)) }
            Column(Modifier.fillMaxWidth().padding(bottom = 6.dp).heightIn(max = 220.dp).clip(Vx.card)
                .background(Vx.raised).border(1.dp, Vx.line2, Vx.card).verticalScroll(rememberScrollState()).testTag("mention-palette")) {
                if (failed) Text("Couldn’t load workspace mentions", color = Vx.text3, modifier = Modifier.padding(12.dp))
                rows.forEach { item ->
                    Row(Modifier.fillMaxWidth().clickable {
                        val insert = item.label + " "
                        field = TextFieldValue(draft.replaceRange(at, cursor, insert), TextRange(at + insert.length))
                    }.padding(horizontal = 14.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                        // The agent's own colour and name, so a tag reads as that agent.
                        Box(Modifier.size(9.dp).clip(CircleShape).background(parseHex(item.color, Vx.text3)))
                        Text(item.name, color = Vx.text, modifier = Modifier.weight(1f).padding(start = 10.dp), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(item.kind, color = Vx.text3, fontSize = 12.sp)
                    }
                }
            }
        }
        AnimatedVisibility(commands.isNotEmpty()) {
            Column(Modifier.fillMaxWidth().padding(bottom = 6.dp).clip(Vx.card).background(Vx.raised).border(1.dp, Vx.line2, Vx.card).padding(4.dp).testTag("slash-palette")) {
                commands.forEach { c ->
                    Row(Modifier.fillMaxWidth().clip(Vx.small).clickable { field = TextFieldValue("/${c.name} ", TextRange(c.name.length + 2)) }.padding(horizontal = 10.dp, vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text("/${c.name}", color = Vx.text, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                        Text(c.description, color = Vx.text3, fontSize = 12.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        }
        Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(24.dp)).background(Vx.raised).border(1.dp, Vx.line2, RoundedCornerShape(24.dp)).padding(start = 6.dp, end = 6.dp, top = 6.dp, bottom = 6.dp), verticalAlignment = Alignment.Bottom) {
            BasicTextField(
                field, { field = it },
                modifier = Modifier.weight(1f).padding(horizontal = 10.dp, vertical = 8.dp).heightIn(min = 20.dp, max = 140.dp).testTag("chat-input"),
                textStyle = TextStyle(color = Vx.text, fontSize = 15.sp, lineHeight = 20.sp),
                cursorBrush = SolidColor(Vx.accentHi),
                decorationBox = { inner -> Box { if (draft.isEmpty()) Text("Message, @ mention, or / command", color = Vx.text3, fontSize = 15.sp, maxLines = 1); inner() } },
            )
            val canSend = draft.isNotBlank()
            if (session.busy && !canSend) RoundIcon(Icons.Default.Close, "Stop", Vx.text, Vx.raised2, Modifier.testTag("stop")) { onStop() }
            else RoundIcon(Icons.Default.Send, "Send", Color.White, if (canSend) Vx.accent else Vx.raised2, Modifier.testTag("send"), enabled = canSend) { onSend(draft.trim()); field = TextFieldValue("") }
        }
        // Vectra sizes its own context and always approves, so neither control
        // has anything to choose.
        val opts = session.options.filterNot { it.id == "context_window" || it.id == "permission_mode" }
        if (opts.isNotEmpty()) Row(Modifier.fillMaxWidth().padding(top = 6.dp, start = 6.dp).horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
            opts.forEach { o -> OptionChip(o, onOption) }
        }
    }
}

@Composable
private fun OptionChip(o: ConfigOption, onOption: (String, String) -> Unit) {
    var open by remember { mutableStateOf(false) }
    val cur = o.choices.firstOrNull { it.value == o.current }
    val label = when (o.id) {
        "context_window" -> if (o.current == "auto") "Context auto" else "Context ${cur?.name ?: o.current}"
        else -> cur?.name ?: o.current
    }
    Box {
        Row(Modifier.clip(RoundedCornerShape(6.dp)).clickable { open = true }.padding(vertical = 2.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(label, color = Vx.text3, fontSize = 11.sp, maxLines = 1)
            Icon(Icons.Default.ArrowDropDown, null, tint = Vx.text3, modifier = Modifier.size(14.dp))
        }
        DropdownMenu(open, { open = false }) {
            Text(o.name, color = Vx.text3, fontSize = 11.sp, modifier = Modifier.padding(horizontal = 12.dp, vertical = 4.dp))
            o.choices.forEach { c -> DropdownMenuItem(text = { Text(c.name, fontSize = 13.sp) }, onClick = { open = false; onOption(o.id, c.value) }, trailingIcon = { if (c.value == o.current) Icon(Icons.Default.Check, null, modifier = Modifier.size(16.dp)) }) }
        }
    }
}

// ---------- small shared controls ----------

@Composable
internal fun Tag(text: String, color: Color = Vx.text3) {
    Text(text, color = color, fontSize = 11.sp, fontWeight = FontWeight.Medium, modifier = Modifier.clip(RoundedCornerShape(5.dp)).background(color.copy(alpha = 0.12f)).padding(horizontal = 6.dp, vertical = 2.dp))
}

@Composable
internal fun PrimaryButton(text: String, enabled: Boolean = true, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Text(text, color = if (enabled) Color.White else Vx.text3, fontSize = 13.sp, fontWeight = FontWeight.Medium,
        modifier = modifier.clip(Vx.small).background(if (enabled) Vx.accent else Vx.raised2).clickable(enabled = enabled, onClick = onClick).padding(horizontal = 12.dp, vertical = 8.dp))
}

@Composable
internal fun QuietButton(text: String, icon: ImageVector? = null, danger: Boolean = false, enabled: Boolean = true, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Row(modifier.clip(Vx.small).border(1.dp, Vx.line2, Vx.small).clickable(enabled = enabled, onClick = onClick).padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        if (icon != null) Icon(icon, null, tint = Vx.text2, modifier = Modifier.size(14.dp))
        Text(text, color = if (danger) Vx.bad else if (enabled) Vx.text else Vx.text3, fontSize = 13.sp, fontWeight = FontWeight.Medium)
    }
}

@Composable
private fun ChoiceChip(text: String, on: Boolean, enabled: Boolean, onClick: () -> Unit) {
    Text(text, color = if (on) Vx.accentHi else Vx.text, fontSize = 13.sp,
        modifier = Modifier.clip(Vx.small).border(1.dp, if (on) Vx.accent else Vx.line2, Vx.small).background(if (on) Vx.accentSoft else Color.Transparent).clickable(enabled = enabled, onClick = onClick).padding(horizontal = 12.dp, vertical = 7.dp))
}

@Composable
internal fun RoundIcon(icon: ImageVector, label: String, tint: Color, bg: Color, modifier: Modifier = Modifier, enabled: Boolean = true, onClick: () -> Unit) {
    Box(modifier.size(36.dp).clip(CircleShape).background(bg).clickable(enabled = enabled, onClick = onClick), contentAlignment = Alignment.Center) {
        Icon(icon, label, tint = tint, modifier = Modifier.size(18.dp))
    }
}
