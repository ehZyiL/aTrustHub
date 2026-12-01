package io.github.ehzyil.connecthub.ui

import io.github.ehzyil.connecthub.core.LibrarySite
import io.github.ehzyil.connecthub.core.normalizeWebsiteURL

internal typealias SavedSite = LibrarySite
internal fun websiteURL(raw: String): String? = normalizeWebsiteURL(raw)

internal fun libraryFailureMessage(code: String): String = when (code) {
    "library_version", "library_unsupported" -> "当前版本无法编辑这份资料，请升级应用后重试。"
    "library_conflict" -> "资料已更新，请核对最新内容后重试这次操作。"
    "library_limit" -> "资料容量已满，原有收藏和迁移源文件已保留。"
    "library_not_found", "library_deleted" -> "关联记录已变化或删除，请重新选择。"
    else -> "本机资料无法读取或保存，原文件已保留；连接功能仍可使用。"
}
