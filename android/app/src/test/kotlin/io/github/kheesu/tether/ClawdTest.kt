package io.github.kheesu.tether

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import io.github.kheesu.tether.ui.SpriteInfo
import io.github.kheesu.tether.ui.blocksOf
import io.github.kheesu.tether.ui.parseClawdManifest
import java.io.File

class ClawdTest {
    @Test
    fun parsesBundledManifestAndAllSheetsExist() {
        val dir = File("src/main/assets/clawd")
        val manifestFile = File(dir, "clawd.json")
        assertTrue("missing ${manifestFile.path}", manifestFile.isFile)
        val manifest = parseClawdManifest(manifestFile.readText())
        assertEquals(setOf("walk", "stretch", "laptop", "snooze", "front"), manifest.keys)

        val walk = manifest.getValue("walk")
        assertEquals("clawd-walk.webp", walk.file)
        assertEquals(120, walk.w)
        assertEquals(85, walk.h)
        assertEquals(8, walk.cols)
        assertEquals(20, walk.frames)
        assertEquals(12f, walk.fps, 0.001f)
        assertEquals(5, walk.left)
        assertEquals(10, walk.px)

        val laptop = manifest.getValue("laptop")
        assertEquals(17, laptop.loopFrom)
        assertEquals(34, laptop.loopTo)

        val front = manifest.getValue("front")
        assertEquals(2, front.px)
        assertEquals(24, front.w)
        assertEquals(16, front.h)
        assertEquals(13, front.frames)

        for ((pose, info) in manifest) {
            assertTrue("missing sheet for $pose: ${info.file}", File(dir, info.file).isFile)
            assertTrue("invalid loop range for $pose", info.loopTo in info.loopFrom until info.frames)
        }
    }

    @Test
    fun frameAtAndUntilChangeFollowIntroLoopAndRest() {
        // Intro 0..1, loop 2..3 at 10 fps (100ms per frame), whole = 400ms, loop = 200ms.
        val info = SpriteInfo(w = 10, h = 10, cols = 4, frames = 5, fps = 10f, loopFrom = 2, loopTo = 3)

        assertEquals(0, info.frameAt(0f))
        assertEquals(0, info.frameAt(99f))
        assertEquals(1, info.frameAt(100f))
        assertEquals(3, info.frameAt(350f))
        // After whole (400ms), repeats 2..3 with no rest.
        assertEquals(2, info.frameAt(400f))
        assertEquals(3, info.frameAt(500f))
        assertEquals(2, info.frameAt(600f))

        assertEquals(100f, info.untilChange(0f), 0.01f)
        assertEquals(25f, info.untilChange(75f), 0.01f)
        assertEquals(60f, info.untilChange(440f), 0.01f)

        // With rest = 500ms: after 400ms holds loopTo (3) for 500ms, then plays 2, 3.
        assertEquals(3, info.frameAt(400f, rest = 500))
        assertEquals(3, info.frameAt(899f, rest = 500))
        assertEquals(2, info.frameAt(900f, rest = 500))
        assertEquals(3, info.frameAt(1000f, rest = 500))
        assertEquals(3, info.frameAt(1100f, rest = 500)) // next rest begins
        assertEquals(350f, info.untilChange(550f, rest = 500), 0.01f)
        assertEquals(40f, info.untilChange(960f, rest = 500), 0.01f)
    }

    @Test
    fun blocksOfMergesAdjacentRunsAndDropsTransparentPixels() {
        val red = 0xFFD97757.toInt()
        val eye = 0xFF161614.toInt()
        val faint = 0x40D97757 // alpha < 128 -> ignored
        val t = 0
        // 4x3 frame:
        // row 0: [t, red, red, faint]
        // row 1: [t, red, red, eye]
        // row 2: [red, red, red, t]
        val px = intArrayOf(
            t, red, red, faint,
            t, red, red, eye,
            red, red, red, t,
        )
        val blocks = blocksOf(px, 4, 3)
        // Expected 3 rectangles:
        // 1) red at (1,0)-(3,2) merged across rows 0 and 1
        // 2) eye at (3,1)-(4,2)
        // 3) red at (0,2)-(3,3) (wider than row 1's run, so starts a new block)
        assertArrayEquals(
            intArrayOf(
                1, 0, 3, 2, red,
                3, 1, 4, 2, eye,
                0, 2, 3, 3, red,
            ),
            blocks,
        )
    }
}
