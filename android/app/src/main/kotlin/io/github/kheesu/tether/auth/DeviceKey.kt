package io.github.kheesu.tether.auth

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.security.keystore.KeyProperties
import androidx.biometric.BiometricManager.Authenticators.BIOMETRIC_STRONG
import androidx.biometric.BiometricManager.Authenticators.DEVICE_CREDENTIAL
import androidx.biometric.BiometricPrompt
import androidx.core.content.ContextCompat
import androidx.fragment.app.FragmentActivity
import kotlinx.coroutines.suspendCancellableCoroutine
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.PrivateKey
import java.security.Signature
import java.security.spec.ECGenParameterSpec
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import io.github.kheesu.tether.tr

/**
 * This phone's P-256 device key in the Android Keystore. It never leaves the
 * secure hardware, and every signature needs the fingerprint or the screen
 * lock, so a stolen token is not enough to sign in again.
 */
class DeviceKey(private val activity: () -> FragmentActivity?) : Signer {
    private val keystore = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    override fun publicKey(): ByteArray {
        keystore.getCertificate(ALIAS)?.let { return it.publicKey.encoded }
        val spec = KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_SIGN)
            .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
            .setDigests(KeyProperties.DIGEST_SHA256)
            .setUserAuthenticationRequired(true)
            .setUserAuthenticationParameters(0, KeyProperties.AUTH_BIOMETRIC_STRONG or KeyProperties.AUTH_DEVICE_CREDENTIAL)
            .build()
        KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore").apply { initialize(spec) }.generateKeyPair()
        return keystore.getCertificate(ALIAS).publicKey.encoded
    }

    override fun delete() = keystore.deleteEntry(ALIAS)

    override suspend fun sign(message: ByteArray, reason: String): ByteArray {
        val key = keystore.getKey(ALIAS, null) as PrivateKey
        val signature = Signature.getInstance("SHA256withECDSA")
        try {
            signature.initSign(key)
        } catch (e: KeyPermanentlyInvalidatedException) {
            throw IllegalStateException(tr("The phone's screen lock changed, so the device key is no longer valid; pair again"), e)
        }
        val host = activity() ?: throw IllegalStateException(tr("Open the app to verify your identity"))
        return suspendCancellableCoroutine { cont ->
            val prompt = BiometricPrompt(host, ContextCompat.getMainExecutor(host), object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                    val unlocked = result.cryptoObject!!.signature!!
                    unlocked.update(message)
                    cont.resume(unlocked.sign())
                }

                override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                    if (cont.isActive) cont.resumeWithException(IllegalStateException(errString.toString()))
                }
            })
            val info = BiometricPrompt.PromptInfo.Builder()
                .setTitle("Tether")
                .setSubtitle(reason)
                .setAllowedAuthenticators(BIOMETRIC_STRONG or DEVICE_CREDENTIAL)
                .build()
            prompt.authenticate(info, BiometricPrompt.CryptoObject(signature))
            cont.invokeOnCancellation { prompt.cancelAuthentication() }
        }
    }

    private companion object {
        const val ALIAS = "tether-device-key"
    }
}
