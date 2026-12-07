package io.github.kheesu.tether

import org.junit.Assert.assertEquals
import org.junit.Test
import io.github.kheesu.tether.net.UploadedAttachment
import io.github.kheesu.tether.state.WebAnnotation
import io.github.kheesu.tether.state.WebAnnotationElement
import io.github.kheesu.tether.state.WebAnnotationRect
import io.github.kheesu.tether.state.formatWebAnnotationsForPrompt

class WebAnnotationsTest {
    @Test
    fun formatsElementAndRegionAnnotationsWithScreenshotsAndOmitsBodyAncestors() {
        val items = listOf(
            WebAnnotation(
                id = "wa-1",
                url = "http://localhost:5733/settings",
                viewportWidth = 1280,
                viewportHeight = 800,
                dpr = 2.0,
                bounds = WebAnnotationRect(x = 100.0, y = 200.0, width = 96.0, height = 36.0),
                element = WebAnnotationElement(
                    tag = "button",
                    text = "保存设置",
                    selector = "#settings-modal > footer > button:nth-of-type(2)",
                    component = "SettingsFooter",
                    source = "src/components/SettingsModal.tsx:142",
                ),
                ancestorSelector = "",
                items = emptyList(),
                comment = "按钮右边距太窄",
                attachment = UploadedAttachment(id = "att-1", name = "annotation.png", mimeType = "image/png", size = 1234),
                includeScreenshot = true,
            ),
            WebAnnotation(
                id = "wa-2",
                url = "http://localhost:5733/settings",
                viewportWidth = 1280,
                viewportHeight = 800,
                dpr = 2.0,
                bounds = WebAnnotationRect(x = 40.0, y = 80.0, width = 320.0, height = 180.0),
                ancestorSelector = "div.pricing-card",
                items = listOf(
                    WebAnnotationElement(tag = "h3", text = "Pro", selector = "h3"),
                    WebAnnotationElement(tag = "span", text = "\$20", selector = "span"),
                    WebAnnotationElement(tag = "button", text = "升级", selector = "button"),
                ),
                comment = "垂直居中对齐一下",
                attachment = UploadedAttachment(id = "att-2", name = "annotation.png", mimeType = "image/png", size = 2345),
                includeScreenshot = true,
            ),
            WebAnnotation(
                id = "wa-3",
                url = "http://localhost:5733/settings",
                viewportWidth = 1280,
                viewportHeight = 800,
                dpr = 2.0,
                bounds = WebAnnotationRect(x = 10.0, y = 10.0, width = 200.0, height = 100.0),
                ancestorSelector = "body",
                items = listOf(WebAnnotationElement(tag = "h1", text = "标题", selector = "h1")),
                comment = "字号偏大",
                includeScreenshot = false,
            ),
        )

        val res = formatWebAnnotationsForPrompt(items, "请按上面修改")

        assertEquals(listOf("att-1", "att-2"), res.attachments.map { it.id })
        assertEquals(
            listOf(
                "[网页批注] http://localhost:5733/settings (1280×800@2x)",
                "",
                "#1 <button> \"保存设置\"（见附图 #1）",
                "- 源码：src/components/SettingsModal.tsx:142 (SettingsFooter)",
                "- 选择器：#settings-modal > footer > button:nth-of-type(2)",
                "- 意见：按钮右边距太窄",
                "",
                "#2 [框选区域 320×180]（见附图 #2）",
                "- 命中：div.pricing-card（h3 \"Pro\"、span \"\$20\"、button \"升级\"）",
                "- 意见：垂直居中对齐一下",
                "",
                "#3 [框选区域 200×100]",
                "- 命中：h1 \"标题\"",
                "- 意见：字号偏大",
                "",
                "请按上面修改",
            ).joinToString("\n"),
            res.text,
        )
    }
}
