package io.github.ehzyil.connecthub.ui

import android.content.Context

internal class AppearanceStore(context: Context) {
    private val preferences = context.getSharedPreferences("hub-presentation", Context.MODE_PRIVATE)

    fun darkTheme(): Boolean = preferences.getBoolean("dark-theme", true)

    @Suppress("UseKtx") // Report persistence failure before changing the visible selection.
    fun save(darkTheme: Boolean): Boolean = preferences.edit().putBoolean("dark-theme", darkTheme).commit()
}
