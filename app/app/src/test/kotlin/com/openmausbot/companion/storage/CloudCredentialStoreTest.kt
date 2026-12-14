package com.openmausbot.companion.storage

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import com.openmausbot.companion.core.TokenStore
import kotlinx.coroutines.runBlocking
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNull

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class CloudCredentialStoreTest {
    private class Vault : TokenStore {
        var value: String? = null
        var unavailable = false
        var failRemove = false
        override suspend fun save(connectionId: String, token: String) { value = token }
        override suspend fun read(connectionId: String): TokenStore.ReadResult =
            if (unavailable) TokenStore.ReadResult.Unavailable(true, "fixture locked")
            else value?.let { TokenStore.ReadResult.Found(it) } ?: TokenStore.ReadResult.Missing
        override suspend fun remove(connectionId: String) { if (!failRemove) value = null }
    }

    private fun prefs(name: String) = ApplicationProvider.getApplicationContext<Context>()
        .getSharedPreferences(name, Context.MODE_PRIVATE)

    @Test
    fun legacyTokenMigratesBeforeItsPlaintextCopyIsRemoved() = runBlocking {
        val prefs = prefs("migration")
        prefs.edit().clear().putString("token", "test-old").putString("email", "fake@example.test").commit()
        val vault = Vault()
        val store = CloudCredentialStore(prefs, vault)
        assertEquals("test-old", store.restore().token)
        assertEquals("test-old", vault.value)
        assertFalse(prefs.contains("token"))
        assertEquals("test-old", store.restore().token)
    }

    @Test
    fun lockedVaultDoesNotSilentlyUsePlaintext() = runBlocking {
        val prefs = prefs("locked")
        prefs.edit().clear().putString("token", "test-old").commit()
        val vault = Vault().apply { unavailable = true }
        assertFailsWith<IllegalStateException> { CloudCredentialStore(prefs, vault).restore() }
        assertNull(vault.value)
    }

    @Test
    fun signOutCannotRestoreAStaleVaultToken() = runBlocking {
        val prefs = prefs("logout")
        prefs.edit().clear().commit()
        val vault = Vault().apply { value = "test-old"; failRemove = true }
        val store = CloudCredentialStore(prefs, vault)
        store.clear()
        assertEquals("", store.restore().token)
        store.save("new@example.test", "test-new")
        assertFalse(prefs.contains("token"))
        assertEquals("test-new", store.restore().token)
    }
}
