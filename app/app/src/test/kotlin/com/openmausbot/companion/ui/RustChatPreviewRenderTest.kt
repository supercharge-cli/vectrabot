package com.openmausbot.companion.ui

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import kotlin.test.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class RustChatPreviewRenderTest {
    @get:Rule
    val compose = createComposeRule()

    @Test
    fun previewSendsOnlyOnTapAndDisplaysTheReply() {
        val messages = mutableListOf<String>()
        deriveDialog { text ->
            messages += text
            "Verified preview reply."
        }
        compose.onNodeWithText("Rust chat preview").assertIsDisplayed()
        compose.onNodeWithText("Send").assertIsNotEnabled()
        compose.onNode(hasSetTextAction()).performTextInput("Hello")
        compose.onNodeWithText("Send").performClick()
        compose.onNodeWithText("Verified preview reply.").assertIsDisplayed()
        compose.runOnIdle { assertEquals(listOf("Hello"), messages) }
    }

    private fun deriveDialog(reply: suspend (String) -> String) {
        compose.setContent {
            CompanionTheme(darkTheme = false) {
                RustChatPreviewDialog(onDismiss = {}, send = reply)
            }
        }
    }
}
