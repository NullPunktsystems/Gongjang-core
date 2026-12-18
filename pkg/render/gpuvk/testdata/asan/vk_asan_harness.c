#include <errno.h>
#include <float.h>
#include <limits.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "vk_engine.h"

static uint32_t *load_spv(const char *dir, const char *name, size_t *outSize) {
    char path[1024];
    snprintf(path, sizeof(path), "%s/%s", dir, name);
    FILE *f = fopen(path, "rb");
    if (!f) {
        fprintf(stderr, "FATAL: cannot open shader %s: %s\n", path, strerror(errno));
        return NULL;
    }
    if (fseek(f, 0, SEEK_END) != 0) {
        fclose(f);
        return NULL;
    }
    long sz = ftell(f);
    if (sz <= 0) {
        fclose(f);
        return NULL;
    }
    rewind(f);
    uint32_t *buf = (uint32_t *)malloc((size_t)sz);
    if (!buf) {
        fclose(f);
        return NULL;
    }
    if (fread(buf, 1, (size_t)sz, f) != (size_t)sz) {
        free(buf);
        fclose(f);
        return NULL;
    }
    fclose(f);
    *outSize = (size_t)sz;
    return buf;
}

static VkFrameParams make_default_params(int w, int h) {
    VkFrameParams p;
    memset(&p, 0, sizeof(p));
    p.width = w;
    p.height = h;
    p.mvp[0] = 1.0f;
    p.mvp[5] = 1.0f;
    p.mvp[10] = 1.0f;
    p.mvp[15] = 1.0f;
    p.eyePos[2] = 5.0f;
    p.eyePos[3] = 1.0f;
    p.bgTop[0] = 0.1f; p.bgTop[1] = 0.12f; p.bgTop[2] = 0.15f; p.bgTop[3] = 1.0f;
    p.bgMid[0] = 0.08f; p.bgMid[1] = 0.10f; p.bgMid[2] = 0.12f; p.bgMid[3] = 1.0f;
    p.bgBot[0] = 0.05f; p.bgBot[1] = 0.06f; p.bgBot[2] = 0.08f; p.bgBot[3] = 1.0f;
    p.darkTheme = 1;
    return p;
}

static int load_all_shaders(const char *shaderDir, VkShaderBlobs *blobs) {
    memset(blobs, 0, sizeof(*blobs));
    blobs->bgVert = load_spv(shaderDir, "bg.vert.spv", &blobs->bgVertSize);
    blobs->bgFrag = load_spv(shaderDir, "bg.frag.spv", &blobs->bgFragSize);
    blobs->meshVert = load_spv(shaderDir, "mesh.vert.spv", &blobs->meshVertSize);
    blobs->meshFrag = load_spv(shaderDir, "mesh.frag.spv", &blobs->meshFragSize);
    blobs->lineVert = load_spv(shaderDir, "line.vert.spv", &blobs->lineVertSize);
    blobs->lineFrag = load_spv(shaderDir, "line.frag.spv", &blobs->lineFragSize);
    blobs->pickVert = load_spv(shaderDir, "pick.vert.spv", &blobs->pickVertSize);
    blobs->pickFrag = load_spv(shaderDir, "pick.frag.spv", &blobs->pickFragSize);
    blobs->ptComp = load_spv(shaderDir, "pathtrace.comp.spv", &blobs->ptCompSize);
    return blobs->bgVert && blobs->bgFrag && blobs->meshVert && blobs->meshFrag &&
           blobs->lineVert && blobs->lineFrag && blobs->pickVert && blobs->pickFrag &&
           blobs->ptComp;
}

static void free_all_shaders(VkShaderBlobs *blobs) {
    free((void *)blobs->bgVert);
    free((void *)blobs->bgFrag);
    free((void *)blobs->meshVert);
    free((void *)blobs->meshFrag);
    free((void *)blobs->lineVert);
    free((void *)blobs->lineFrag);
    free((void *)blobs->pickVert);
    free((void *)blobs->pickFrag);
    free((void *)blobs->ptComp);
}

int main(int argc, char **argv) {
    const char *shaderDir = (argc > 1) ? argv[1] : "shaders";
    const char *mode = (argc > 2) ? argv[2] : "all";

    VkShaderBlobs blobs;
    if (!load_all_shaders(shaderDir, &blobs)) {
        return 2;
    }

    char errBuf[256] = {0};
    VkEngine *eng = vk_engine_create(&blobs, errBuf, sizeof(errBuf));
    if (!eng) {
        fprintf(stderr, "SKIP: Vulkan unavailable: %s\n", errBuf);
        free_all_shaders(&blobs);
        return 77;
    }
    printf("Vulkan device: %s | %s\n", vk_engine_device_name(eng), vk_engine_driver_info(eng));

    int failures = 0;

    // 1. Null safety
    if (strcmp(mode, "all") == 0 || strcmp(mode, "null") == 0) {
        printf("[TEST] null pointers\n");
        if (vk_engine_render(NULL, NULL, NULL) == 0) failures++;
        if (vk_engine_render(eng, NULL, NULL) == 0) failures++;
        if (vk_engine_render_mapped(eng, NULL, NULL, NULL) == 0) failures++;
        if (vk_engine_pick(eng, NULL, 0, 0, NULL) == 0) failures++;
        if (vk_engine_pick_rect(eng, NULL, 0, 0, 1, 1, NULL) == 0) failures++;
        if (vk_engine_upload_scene(NULL, NULL, 0, NULL, 0, NULL, 0, NULL, 0, NULL, 0) == 0) failures++;
        if (vk_engine_pathtrace(eng, NULL, NULL) == 0) failures++;
        vk_engine_memory_stats(NULL, NULL);
        vk_engine_destroy(NULL);
    }

    // 2. Resize thrashing: 0x0, negative, 1x1, 64x64, 8192x8192, back to 64x64
    if (strcmp(mode, "all") == 0 || strcmp(mode, "resize") == 0) {
        printf("[TEST] resize thrashing (0x0, -5x-5, 1x1, 8192x8192)\n");
        uint8_t tiny[4] = {0};
        VkFrameParams p0 = make_default_params(0, 0);
        // 0x0 must NOT write out-of-bounds or succeed on a 0-sized frame
        if (vk_engine_render(eng, &p0, tiny) == 0) {
            fprintf(stderr, "FAIL[resize-0x0]: vk_engine_render succeeded on 0x0 frame (risk of OOB write to 0-byte dstRGBA)\n");
            failures++;
        }
        VkFrameParams pneg = make_default_params(-16, -16);
        if (vk_engine_render(eng, &pneg, tiny) == 0) {
            fprintf(stderr, "FAIL[resize-neg]: vk_engine_render succeeded on negative dimensions\n");
            failures++;
        }

        const int dims[][2] = {{1, 1}, {16, 16}, {1, 1}, {8192, 8192}, {64, 64}, {1, 1}, {256, 128}};
        for (size_t i = 0; i < sizeof(dims) / sizeof(dims[0]); i++) {
            int w = dims[i][0], h = dims[i][1];
            VkFrameParams p = make_default_params(w, h);
            const uint8_t *mapped = NULL;
            size_t outBytes = 0;
            int rc = vk_engine_render_mapped(eng, &p, &mapped, &outBytes);
            if (rc != 0) {
                fprintf(stderr, "WARN: render_mapped %dx%d returned %d\n", w, h, rc);
            } else if (outBytes != (size_t)w * (size_t)h * 4) {
                fprintf(stderr, "FAIL: render_mapped %dx%d outBytes=%zu\n", w, h, outBytes);
                failures++;
            }
        }
    }

    // 3. Overflow / huge vertex & BVH counts
    if (strcmp(mode, "all") == 0 || strcmp(mode, "overflow") == 0) {
        printf("[TEST] vertex/BVH count integer overflow & oversized counts\n");
        VkMeshVertex dummyV;
        memset(&dummyV, 0, sizeof(dummyV));
        // SIZE_MAX / sizeof(VkMeshVertex) + 1 overflows size_t multiplication!
        size_t wrapCount = (SIZE_MAX / sizeof(VkMeshVertex)) + 1;
        if (vk_engine_upload_scene(eng, &dummyV, wrapCount, NULL, 0, NULL, 0, NULL, 0, NULL, 0) == 0) {
            fprintf(stderr, "FAIL[vbo-overflow]: vk_engine_upload_scene accepted wrap-around count %zu\n", wrapCount);
            failures++;
        }
        // UINT32_MAX + 1 truncates to 0 in uint32_t count or overflows
        size_t truncCount = (size_t)UINT32_MAX + 1;
        if (vk_engine_upload_scene(eng, &dummyV, truncCount, NULL, 0, NULL, 0, NULL, 0, NULL, 0) == 0) {
            fprintf(stderr, "FAIL[vbo-trunc]: vk_engine_upload_scene accepted >UINT32_MAX count\n");
            failures++;
        }
        // NULL pointer with non-zero count in upload_bvh
        if (vk_engine_upload_bvh(eng, NULL, 10, NULL, 0) == 0) {
            fprintf(stderr, "FAIL[bvh-null]: vk_engine_upload_bvh accepted NULL nodes with count=10\n");
            failures++;
        }
        size_t bvhWrap = (SIZE_MAX / sizeof(VkBVHNode)) + 1;
        VkBVHNode dummyN;
        memset(&dummyN, 0, sizeof(dummyN));
        if (vk_engine_upload_bvh(eng, &dummyN, bvhWrap, NULL, 0) == 0) {
            fprintf(stderr, "FAIL[bvh-overflow]: vk_engine_upload_bvh accepted wrap-around nodeCount\n");
            failures++;
        }
    }

    // 4. Degenerate NaN / Inf vertices & normals
    if (strcmp(mode, "all") == 0 || strcmp(mode, "nan") == 0) {
        printf("[TEST] degenerate NaN/Inf vertices and normals\n");
        VkMeshVertex nanVerts[3];
        memset(nanVerts, 0, sizeof(nanVerts));
        for (int i = 0; i < 3; i++) {
            nanVerts[i].px = (i == 0) ? NAN : ((i == 1) ? INFINITY : -INFINITY);
            nanVerts[i].py = NAN;
            nanVerts[i].pz = INFINITY;
            nanVerts[i].nx = NAN;
            nanVerts[i].ny = -INFINITY;
            nanVerts[i].nz = 0.0f;
            nanVerts[i].a = 1.0f;
            nanVerts[i].pickID = 42;
        }
        if (vk_engine_upload_scene(eng, nanVerts, 3, nanVerts, 3, nanVerts, 3, NULL, 0, NULL, 0) != 0) {
            fprintf(stderr, "FAIL[nan-upload]: upload_scene failed on NaN verts\n");
            failures++;
        }
        VkFrameParams p = make_default_params(64, 64);
        p.hasWire = 1;
        uint8_t *rgba = (uint8_t *)malloc(64 * 64 * 4);
        if (vk_engine_render(eng, &p, rgba) != 0) {
            fprintf(stderr, "FAIL[nan-render]: render failed on NaN verts\n");
            failures++;
        }
        free(rgba);
    }

    // 5. Out-of-range pick coordinates & pick_rect signed integer overflow
    if (strcmp(mode, "all") == 0 || strcmp(mode, "pick") == 0) {
        printf("[TEST] out-of-range pick & pick_rect signed overflow\n");
        VkFrameParams p = make_default_params(64, 64);
        uint32_t id = 999;
        if (vk_engine_pick(eng, &p, -1, 0, &id) != 0 || id != 0) failures++;
        if (vk_engine_pick(eng, &p, 0, -1, &id) != 0 || id != 0) failures++;
        if (vk_engine_pick(eng, &p, INT_MIN, INT_MIN, &id) != 0 || id != 0) failures++;
        if (vk_engine_pick(eng, &p, 64, 0, &id) != 0 || id != 0) failures++;
        if (vk_engine_pick(eng, &p, INT_MAX, INT_MAX, &id) != 0 || id != 0) failures++;

        uint32_t rectOut[4] = {0};
        // Signed integer overflow PoV: x0 = INT_MAX, rw = 1 -> x0 + rw overflows signed int!
        if (vk_engine_pick_rect(eng, &p, INT_MAX, 0, 1, 1, rectOut) == 0) {
            fprintf(stderr, "FAIL[pick-rect-overflow-x]: vk_engine_pick_rect succeeded on x0=INT_MAX, rw=1\n");
            failures++;
        }
        if (vk_engine_pick_rect(eng, &p, 0, INT_MAX, 1, 1, rectOut) == 0) {
            fprintf(stderr, "FAIL[pick-rect-overflow-y]: vk_engine_pick_rect succeeded on y0=INT_MAX, rh=1\n");
            failures++;
        }
        if (vk_engine_pick_rect(eng, &p, -1, 0, 1, 1, rectOut) == 0) failures++;
        if (vk_engine_pick_rect(eng, &p, 60, 60, 10, 10, rectOut) == 0) failures++;
    }

    // 6. Pathtrace huge dimensions overflow (pixCount * 16 wraps uint64_t)
    if (strcmp(mode, "all") == 0 || strcmp(mode, "pt") == 0) {
        printf("[TEST] pathtrace huge dimensions overflow\n");
        VkPTParams ptp;
        memset(&ptp, 0, sizeof(ptp));
        ptp.width = 0x40000000;
        ptp.height = 0x40000000;
        uint8_t dummyDst[4] = {0};
        if (vk_engine_pathtrace(eng, &ptp, dummyDst) == 0) {
            fprintf(stderr, "FAIL[pt-overflow]: vk_engine_pathtrace succeeded on 2^30 x 2^30\n");
            failures++;
        }
    }

    // 7. Decal upload failure UAF check (oversized decal must not leave destroyed decalView in descriptor set)
    if (strcmp(mode, "all") == 0 || strcmp(mode, "decal") == 0) {
        printf("[TEST] decal oversized upload failure & subsequent render\n");
        VkDecalUBO ubo;
        memset(&ubo, 0, sizeof(ubo));
        uint8_t px[4] = {255, 0, 0, 255};
        // First upload valid 1x1 decal
        if (vk_engine_upload_decals(eng, &ubo, px, 1, 1) != 0) failures++;
        // Now attempt invalid oversized decal (e.g. INT_MAX x 1)
        if (vk_engine_upload_decals(eng, &ubo, px, INT_MAX, 1) == 0) {
            fprintf(stderr, "FAIL[decal-oversized]: accepted INT_MAX x 1 decal\n");
            failures++;
        }
        // Subsequent render must NOT use a destroyed VkImageView!
        VkFrameParams p = make_default_params(32, 32);
        uint8_t *rgba = (uint8_t *)malloc(32 * 32 * 4);
        if (vk_engine_render(eng, &p, rgba) != 0) {
            fprintf(stderr, "FAIL[decal-recover]: render failed after failed decal upload\n");
            failures++;
        }
        free(rgba);
    }

    // 8. Rapid theme re-tint & create/destroy cycles
    if (strcmp(mode, "all") == 0 || strcmp(mode, "cycles") == 0) {
        printf("[TEST] rapid theme re-tint & create/destroy cycles\n");
        VkMeshVertex tv[3];
        memset(tv, 0, sizeof(tv));
        tv[0].px = -1; tv[1].px = 1; tv[2].py = 1;
        VkLineVertex lv[2];
        memset(lv, 0, sizeof(lv));
        lv[1].px = 1;
        uint8_t *rgba = (uint8_t *)malloc(64 * 64 * 4);
        VkFrameParams p = make_default_params(64, 64);
        for (int i = 0; i < 20; i++) {
            p.darkTheme = i & 1;
            if (vk_engine_upload_theme_buffers(eng, tv, 3, lv, 2, lv, 2) != 0) failures++;
            if (vk_engine_render(eng, &p, rgba) != 0) failures++;
        }
        free(rgba);

        vk_engine_destroy(eng);
        eng = NULL;

        for (int i = 0; i < 5; i++) {
            VkEngine *e2 = vk_engine_create(&blobs, errBuf, sizeof(errBuf));
            if (!e2) {
                fprintf(stderr, "FAIL[cycle-%d]: recreate failed: %s\n", i, errBuf);
                failures++;
                break;
            }
            VkFrameParams p2 = make_default_params(32, 32);
            const uint8_t *mapped = NULL;
            size_t outBytes = 0;
            if (vk_engine_render_mapped(e2, &p2, &mapped, &outBytes) != 0) failures++;
            vk_engine_destroy(e2);
        }
    }

    if (eng) {
        vk_engine_destroy(eng);
    }
    free_all_shaders(&blobs);
    printf("ASan/UBSan harness finished: failures=%d\n", failures);
    return failures == 0 ? 0 : 1;
}
