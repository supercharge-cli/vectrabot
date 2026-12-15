package com.openmausbot.companion.ui

import android.annotation.SuppressLint
import android.view.ViewGroup
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView

/**
 * Minimal in-app browser: a full-screen dialog with a WebView, so links the bot
 * shares open over the chat instead of kicking the user to an external browser.
 * External links stay in the dialog; only Close leaves it.
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
internal fun InAppBrowserDialog(url: String, onDismiss: () -> Unit) {
    var view by remember { mutableStateOf<WebView?>(null) }
    var current by remember { mutableStateOf(url) }
    var canGoBack by remember { mutableStateOf(false) }

    BackHandler(enabled = true) {
        val v = view
        if (v != null && v.canGoBack()) v.goBack() else onDismiss()
    }

    Column(Modifier.fillMaxSize().background(Vx.bg)) {
        Row(
            Modifier.fillMaxWidth().background(Vx.raised).padding(horizontal = 4.dp, vertical = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            IconButton(onClick = {
                val v = view
                if (v != null && v.canGoBack()) v.goBack() else onDismiss()
            }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Back", tint = Vx.text) }
            Text(
                current.removePrefix("https://").removePrefix("http://").substringBefore('/'),
                color = Vx.text2,
                fontSize = 13.sp,
                maxLines = 1,
                modifier = Modifier.weight(1f),
            )
            IconButton(onClick = { view?.reload() }) { Icon(Icons.Default.Refresh, "Reload", tint = Vx.text) }
            IconButton(onClick = onDismiss) { Icon(Icons.Default.Close, "Close", tint = Vx.text) }
        }
        AndroidView(
            factory = { context ->
                WebView(context).apply {
                    layoutParams = ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
                    webViewClient = object : WebViewClient() {
                        override fun shouldOverrideUrlLoading(v: WebView, request: WebResourceRequest): Boolean {
                            current = request.url.toString()
                            return false
                        }

                        override fun doUpdateVisitedHistory(v: WebView, visited: String?, isReload: Boolean) {
                            current = visited ?: current
                            canGoBack = v.canGoBack()
                        }
                    }
                    webChromeClient = WebChromeClient()
                    settings.javaScriptEnabled = true
                    settings.domStorageEnabled = true
                    settings.useWideViewPort = true
                    settings.loadWithOverviewMode = true
                    loadUrl(url)
                }.also { view = it }
            },
            modifier = Modifier.weight(1f),
        )
    }
}
