package io.github.kheesu.tether.auth

/** Holds the device key: on a phone the Keystore's, behind the fingerprint or screen lock. */
interface Signer {
    /** The P-256 public key as SubjectPublicKeyInfo DER, made on first use. */
    fun publicKey(): ByteArray

    /** An ASN.1 ECDSA-SHA256 signature over message; reason tells the person why. */
    suspend fun sign(message: ByteArray, reason: String): ByteArray

    /** Forgets the key, for pairing anew. */
    fun delete()
}

/** A few private string settings. */
interface Settings {
    operator fun get(name: String): String?
    operator fun set(name: String, value: String?)
}
