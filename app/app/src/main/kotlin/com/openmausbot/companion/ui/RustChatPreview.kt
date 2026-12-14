package com.openmausbot.companion.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

/** Separate from the current composer and transcript. Only enabled in the preview APK. */
@Composable
internal fun RustChatPreviewDialog(
    onDismiss: () -> Unit,
    send: suspend (String) -> String,
) {
    val scope = rememberCoroutineScope()
    var draft by remember { mutableStateOf("") }
    var reply by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    AlertDialog(
        title = { Text("Rust chat preview") },
        onDismissRequest = onDismiss,
        text = {
            Column(
                Modifier.verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text("Text only. Uses your selected model without starting a coding worker.")
                if (reply.isNotEmpty()) Text(reply)
                error?.let { Text(it) }
                if (busy) Text("Waiting for the reply…")
                OutlinedTextField(
                    value = draft,
                    onValueChange = { draft = it.take(8192) },
                    label = { Text("Preview message") },
                    modifier = Modifier.fillMaxWidth(),
                    minLines = 2,
                    maxLines = 5,
                    enabled = !busy,
                )
            }
        },
        confirmButton = {
            TextButton(
                enabled = !busy && draft.isNotBlank() && draft.toByteArray(Charsets.UTF_8).size <= 8192,
                onClick = {
                    if (!busy) {
                        busy = true
                        val text = draft.trim()
                        error = null
                        reply = ""
                        scope.launch {
                            try {
                                reply = send(text)
                                draft = ""
                            } catch (cancelled: CancellationException) {
                                throw cancelled
                            } catch (failed: Exception) {
                                error = failed.message ?: "The Rust preview couldn’t confirm a reply."
                            } finally {
                                busy = false
                            }
                        }
                    }
                },
            ) { Text("Send") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Close") } },
    )
}
