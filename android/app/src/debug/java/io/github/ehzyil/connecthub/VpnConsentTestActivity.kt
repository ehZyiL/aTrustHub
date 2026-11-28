package io.github.ehzyil.connecthub

import android.app.Activity
import android.os.Bundle
import android.view.WindowManager
import android.widget.TextView

// Debug instrumentation needs a consent window without the normal homepage's
// automatic core startup. This Activity never reads configuration or credentials.
class VpnConsentTestActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        setContentView(TextView(this).apply { text = "Connect Hub · VPN test" })
    }
}
