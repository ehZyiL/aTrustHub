package io.github.ehzyil.connecthub.core

import org.json.JSONArray
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class CatalogTest {
    @Test fun goMatchingContractSupportsMultipleFieldsAndChinese() {
        val cases = javaClass.classLoader!!.getResourceAsStream("matching-contract.json")!!.use { parseJSON(it.readBytes()) as JSONArray }
        for (i in 0 until cases.length()) {
            val c = cases.getJSONObject(i)
            val fields = c.getJSONArray("fields")
            val values = (0 until fields.length()).map { fields.getString(it) }.toTypedArray()
            assertEquals(c.getString("query"), c.getBoolean("matches"), catalogMatches(c.getString("query"), *values))
        }
    }
}
