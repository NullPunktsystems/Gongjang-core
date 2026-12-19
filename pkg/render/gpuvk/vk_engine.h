#ifndef APERTURE_VK_ENGINE_H
#define APERTURE_VK_ENGINE_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct VkEngine VkEngine;

typedef struct VkMeshVertex {
    float    px, py, pz;
    float    nx, ny, nz;
    float    r, g, b, a;
    float    met, rough, sp, scl;
    float    rr, rg, rb, rStr;
    uint32_t pickID;
} VkMeshVertex;

typedef struct VkLineVertex {
    float px, py, pz;
    float r, g, b, a;
    float fadeRadius;
} VkLineVertex;

typedef struct VkBVHNode {
    float    minX, minY, minZ;
    uint32_t leftFirst;
    float    maxX, maxY, maxZ;
    uint32_t triCount;
} VkBVHNode;

typedef struct VkPTTri {
    float v0x, v0y, v0z, metallic;
    float e1x, e1y, e1z, roughness;
    float e2x, e2y, e2z, transmission;
    float n0x, n0y, n0z, ior;
    float n1x, n1y, n1z, emissR;
    float n2x, n2y, n2z, emissG;
    float albR, albG, albB, albA;
    float emissB, coatWeight, flags, pad;
} VkPTTri;

typedef struct VkPTParams {
    float    eye[4];
    float    right[4];
    float    up[4];
    float    fwd[4];
    float    sceneCenter[4];
    float    slicePlane[4];
    int32_t  width;
    int32_t  height;
    int32_t  sampleIndex;
    int32_t  sampleCount;
    uint32_t nodeCount;
    uint32_t triCount;
    int32_t  darkTheme;
    int32_t  sliceEnabled;
} VkPTParams;

typedef struct VkShaderBlobs {
    const uint32_t *bgVert;   size_t bgVertSize;
    const uint32_t *bgFrag;   size_t bgFragSize;
    const uint32_t *meshVert; size_t meshVertSize;
    const uint32_t *meshFrag; size_t meshFragSize;
    const uint32_t *lineVert; size_t lineVertSize;
    const uint32_t *lineFrag; size_t lineFragSize;
    const uint32_t *pickVert; size_t pickVertSize;
    const uint32_t *pickFrag; size_t pickFragSize;
    const uint32_t *ptComp;   size_t ptCompSize;
} VkShaderBlobs;

#define VK_MAX_DECALS 4

typedef struct VkDecalProj {
    float   anchorAndOp[4]; // xyz = anchorCAD, w = opacity (0..1)
    float   sizeAndRot[4];  // x = widthM, y = heightM, z = cos(rotRad), w = sin(rotRad)
    float   uvRect[4];      // x = u0, y = v0, z = uScale, w = vScale in atlas
    int32_t flags[4];       // x = surfaceType (1=fuseSide,2=tailFin,3=wingUpper,4=wingLower), y = mirrorLR, z = active, w = pad
} VkDecalProj;

typedef struct VkDecalUBO {
    int32_t     count;
    int32_t     pad[3];
    float       bboxMin[4];
    float       bboxMax[4];
    VkDecalProj decals[VK_MAX_DECALS];
} VkDecalUBO;

typedef struct VkFrameParams {
    int   width;
    int   height;
    float mvp[16];
    float eyePos[4];
    float slicePlane[4];
    float wireColor[4];
    float bgTop[4];
    float bgMid[4];
    float bgBot[4];
    float gridCenter[4];
    int   sliceEnabled;
    int   colormapID;
    int   hasWire;
    int   meshModeOverride; // 0=Studio PBR, 1=solid HLR occluder fill, 2=CAD solid + edges, 3=CAD solid
    int      skipTranslucentPick;
    int      darkTheme;
    uint32_t selLineStart;
} VkFrameParams;

// Lifecycle
VkEngine* vk_engine_create(const VkShaderBlobs *shaders, char *errBuf, size_t errBufLen);
void      vk_engine_destroy(VkEngine *eng);

// Device metadata
const char* vk_engine_device_name(const VkEngine *eng);
const char* vk_engine_driver_info(const VkEngine *eng);
int         vk_engine_sample_count(const VkEngine *eng);

// Exact Vulkan device memory accounting (sum of active vkAllocateMemory allocations)
typedef struct VkMemoryStats {
    uint64_t totalAllocatedBytes;
    uint64_t deviceLocalBytes;
    uint64_t hostVisibleBytes;
    uint64_t renderTargetBytes;
    uint64_t vboBytes;
    uint64_t decalBytes;
    uint64_t readbackBytes;
    uint64_t pathTraceBytes;
    uint32_t activeAllocations;
} VkMemoryStats;

void vk_engine_memory_stats(const VkEngine *eng, VkMemoryStats *out);

// Cached GPU buffer uploads (0-byte cost on camera-only frames)
int vk_engine_upload_scene(
    VkEngine *eng,
    const VkMeshVertex *opaqueVerts, size_t opaqueCount,
    const VkMeshVertex *wireVerts, size_t wireCount,
    const VkMeshVertex *translucentVerts, size_t translucentCount,
    const VkLineVertex *gridLines, size_t gridCount,
    const VkLineVertex *overlayLines, size_t overlayCount
);

// Fast theme-only GPU buffer upload: updates only translucent (ground shadow), grid, and overlay lines,
// leaving heavy opaque/wire mesh VBOs and decal textures untouched in VRAM.
int vk_engine_upload_theme_buffers(
    VkEngine *eng,
    const VkMeshVertex *translucentVerts, size_t translucentCount,
    const VkLineVertex *gridLines, size_t gridCount,
    const VkLineVertex *overlayLines, size_t overlayCount
);

// Upload GPU-textured livery decal projection UBO and RGBA8 atlas texture
int vk_engine_upload_decals(
    VkEngine *eng,
    const VkDecalUBO *ubo,
    const uint8_t *atlasRGBA,
    int atlasWidth,
    int atlasHeight
);

// Render main 4x MSAA frame and copy RGBA8 directly into dstRGBA (size >= w*h*4)
int vk_engine_render(VkEngine *eng, const VkFrameParams *params, uint8_t *dstRGBA);

// Render main 4x MSAA frame and return the persistently-mapped host-cached readback buffer pointer
// (valid until the next render/resize/destroy call under the caller's mutex) for parallel Go copy.
int vk_engine_render_mapped(VkEngine *eng, const VkFrameParams *params, const uint8_t **outMapped, size_t *outBytes);

// Render main 4x MSAA frame directly into page-aligned caller memory via VK_EXT_external_memory_host
// when supported (setting *outUsedDirect = 1 and skipping CPU memcpy), or fall back to readbackBuf
// (*outUsedDirect = 0, returning outMapped/outBytes).
int vk_engine_render_direct(
    VkEngine *eng,
    const VkFrameParams *params,
    uint8_t *hostDst,
    size_t hostCap,
    const uint8_t **outMapped,
    size_t *outBytes,
    int *outUsedDirect
);

// Exported non-owning resolve image handle for zero-copy GPU composition.
typedef struct VkExportedImage {
    uint64_t vkImage;
    uint64_t vkView;
    int32_t  vkFormat;
    int32_t  vkLayout;
    int32_t  width;
    int32_t  height;
} VkExportedImage;

// Export the current resolved offscreen VkImage/VkImageView handles for zero-copy
// presentation (returns 0 on success, -1 if no render targets are allocated).
int vk_engine_export_resolve_image(const VkEngine *eng, VkExportedImage *out);

// Exported Linux DMABUF descriptor for zero-copy Vulkan -> OpenGL EGL composition.
// The FD is owned by VkEngine and remains valid until the next viewport resize or destroy.
typedef struct VkExportedDMABUF {
    int      fd;
    int32_t  width;
    int32_t  height;
    int32_t  stride;
    int32_t  offset;
    uint32_t fourcc;
    uint64_t modifier;
    uint64_t resizeGen;
} VkExportedDMABUF;

// Export the current resolved offscreen image's Linux DMABUF FD (created once per resize).
// Returns 0 on success, -1 if DMABUF export is unavailable or targets are unallocated.
int vk_engine_export_dmabuf(const VkEngine *eng, VkExportedDMABUF *out);

// Render main 4x MSAA frame into resolveImg with zero CPU readback (skips staging copy).
int vk_engine_render_gpu(VkEngine *eng, const VkFrameParams *params, VkExportedImage *outExport);

// Lazy hardware R32_UINT pick pass + single-pixel readback at (x, y)
int vk_engine_pick(VkEngine *eng, const VkFrameParams *params, int x, int y, uint32_t *outPickID);

// Single-pass hardware R32_UINT pick pass + sub-rectangle readback (size >= rw*rh uint32_t)
int vk_engine_pick_rect(VkEngine *eng, const VkFrameParams *params, int x0, int y0, int rw, int rh, uint32_t *outPickIDs);

// Upload flat SAH-binned BVH and PBR triangles for Vulkan Compute path tracing
int vk_engine_upload_bvh(
    VkEngine *eng,
    const VkBVHNode *nodes, size_t nodeCount,
    const VkPTTri *tris, size_t triCount
);

// Dispatch one progressive GPU path-trace sample + bilateral denoise + AgX tone map
int vk_engine_pathtrace(VkEngine *eng, const VkPTParams *params, uint8_t *dstRGBA);

#ifdef __cplusplus
}
#endif

#endif // APERTURE_VK_ENGINE_H
