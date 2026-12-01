package io.github.ehzyil.connecthub.core

import java.util.Locale

internal fun catalogMatches(query: String, vararg fields: String): Boolean {
    val text = fields.joinToString("\n").lowercase(Locale.ROOT)
    val words = query.lowercase(Locale.ROOT).splitToSequence(' ', '\t', '\n', '\r', '\u000b', '\u000c', '\u0085', '\u00a0',
        '\u1680', '\u2000', '\u2001', '\u2002', '\u2003', '\u2004', '\u2005', '\u2006', '\u2007', '\u2008', '\u2009', '\u200a',
        '\u2028', '\u2029', '\u202f', '\u205f', '\u3000').filter { it.isNotEmpty() }
    return words.all { text.contains(it) }
}
