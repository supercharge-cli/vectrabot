package com.openmausbot.companion.storage

import android.content.SharedPreferences
import com.openmausbot.companion.core.TokenStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** Uses the existing Android Keystore and never falls back to a plaintext session. */
internal class CloudCredentialStore(
    private val prefs: SharedPreferences,
    private val secure: TokenStore,
) {
    internal data class Account(val email: String, val token: String)
    private val lock = Mutex()

    suspend fun restore(): Account = lock.withLock {
        withContext(Dispatchers.IO) {
            val email = prefs.getString("email", "").orEmpty()
            if (prefs.getBoolean(SIGNED_OUT, false)) return@withContext Account(email, "")
            when (val saved = secure.read(KEY)) {
                is TokenStore.ReadResult.Found -> {
                    if (prefs.contains("token")) dropLegacyToken()
                    Account(email, saved.token)
                }
                TokenStore.ReadResult.Missing -> {
                    val previous = prefs.getString("token", "").orEmpty()
                    if (previous.isNotBlank()) {
                        secure.save(KEY, previous)
                        dropLegacyToken()
                    }
                    Account(email, previous)
                }
                is TokenStore.ReadResult.Unavailable ->
                    throw IllegalStateException("Couldn’t unlock the saved cloud session. Sign in again.")
            }
        }
    }

    suspend fun save(email: String, token: String) = lock.withLock {
        withContext(Dispatchers.IO) {
            require(token.isNotBlank()) { "The cloud did not return a session." }
            secure.save(KEY, token)
            check(prefs.edit().putString("email", email).remove("token").remove(SIGNED_OUT).commit()) {
                "Couldn’t finish saving the cloud session."
            }
        }
    }

    suspend fun clear() = lock.withLock {
        withContext(Dispatchers.IO) {
            // Mark signed out first. A failed Keystore erase won't restore the old session.
            check(prefs.edit().remove("email").remove("token").putBoolean(SIGNED_OUT, true).commit()) {
                "Couldn’t finish clearing the saved cloud session."
            }
            secure.remove(KEY)
        }
    }

    private fun dropLegacyToken() {
        check(prefs.edit().remove("token").commit()) { "Couldn’t remove the old session data." }
    }

    private companion object {
        const val KEY = "vectra-cloud-account"
        const val SIGNED_OUT = "cloud_session_signed_out"
    }
}
