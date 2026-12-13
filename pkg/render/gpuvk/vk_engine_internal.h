#ifndef APERTURE_VK_ENGINE_INTERNAL_H
#define APERTURE_VK_ENGINE_INTERNAL_H

#include "vk_engine.h"

#include <vulkan/vulkan.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct GpuBuffer {
    VkBuffer       buf;
    VkDeviceMemory mem;
    void          *mapped;
    VkDeviceSize   capacity;
    uint32_t       count;
} GpuBuffer;

typedef struct BgPushConst {
    float topColor[4];
    float midColor[4];
    float botColor[4];
} BgPushConst;

typedef struct MeshPushConst {
    float   mvp[16];
    float   eyePos[4];
    float   slicePlane[4];
    float   overrideColor[4];
    int32_t flags[4];
} MeshPushConst;

typedef struct LinePushConst {
    float mvp[16];
    float gridCenter[4];
    float slicePlane[4];
} LinePushConst;

struct VkEngine {
    VkInstance               instance;
    VkPhysicalDevice         physDev;
    VkDevice                 device;
    VkQueue                  queue;
    uint32_t                 queueFamily;
    VkPhysicalDeviceMemoryProperties memProps;
    VkSampleCountFlagBits    msaaSamples;
    int                      hasWireMode;
    int                      hasWideLines;
    float                    maxLineWidth;

    char deviceName[256];
    char driverInfo[256];

    VkCommandPool   cmdPool;
    VkCommandBuffer cmdBuf;
    VkFence         fence;

    VkRenderPass mainRenderPass;
    VkRenderPass pickRenderPass;

    VkPipelineLayout bgLayout;
    VkPipelineLayout meshLayout;
    VkPipelineLayout lineLayout;

    VkPipeline pipeBg;
    VkPipeline pipeMeshOpaque;
    VkPipeline pipeMeshWire;
    VkPipeline pipeMeshTranslucentBack;
    VkPipeline pipeMeshTranslucentFront;
    VkPipeline pipeLine;
    VkPipeline pipeLineNoDepth;
    VkPipeline pipePick;

    // Offscreen targets (resized lazily)
    int            width;
    int            height;
    VkImage        msaaColorImg;
    VkDeviceMemory msaaColorMem;
    VkImageView    msaaColorView;

    VkImage        msaaDepthImg;
    VkDeviceMemory msaaDepthMem;
    VkImageView    msaaDepthView;

    VkImage        resolveImg;
    VkDeviceMemory resolveMem;
    VkImageView    resolveView;

    VkFramebuffer  mainFB;
    GpuBuffer      readbackBuf;

    // Pick targets (1x R32_UINT)
    VkImage        pickImg;
    VkDeviceMemory pickMem;
    VkImageView    pickView;

    VkImage        pickDepthImg;
    VkDeviceMemory pickDepthMem;
    VkImageView    pickDepthView;

    VkFramebuffer  pickFB;
    GpuBuffer      pickReadbackBuf;

    // Cached GPU Vertex Buffers
    GpuBuffer vbOpaque;
    GpuBuffer vbWire;
    GpuBuffer vbTranslucent;
    GpuBuffer vbGridLines;
    GpuBuffer vbOverlayLines;

    // GPU-textured livery decals (mesh fragment descriptor set 0)
    VkDescriptorSetLayout meshDescLayout;
    VkDescriptorPool      meshDescPool;
    VkDescriptorSet       meshDescSet;
    GpuBuffer             uboDecals;
    GpuBuffer             decalStagingBuf;
    VkImage               decalImg;
    VkDeviceMemory        decalMem;
    VkImageView           decalView;
    VkSampler             decalSampler;
    int                   decalImgWidth;
    int                   decalImgHeight;

    // Vulkan Compute Progressive Path Tracer resources
    int                   hasCompute;
    VkDescriptorSetLayout ptDescLayout;
    VkDescriptorPool      ptDescPool;
    VkDescriptorSet       ptDescSet;
    VkPipelineLayout      ptPipeLayout;
    VkPipeline            pipePT;

    GpuBuffer ssboBVHNodes;
    GpuBuffer ssboPTTris;
    GpuBuffer ssboPTAccum;
    GpuBuffer ssboPTGuide;
    GpuBuffer ssboPTOut;
    GpuBuffer ssboPTDenoise;
    GpuBuffer uboPTParams;
    int       ptWidth;
    int       ptHeight;
    int       ptDescDirty;
};

// Internal helpers implemented in vk_engine.c
uint32_t vk_eng_find_mem_type(const VkEngine *eng, uint32_t typeBits, VkMemoryPropertyFlags props);
void     vk_eng_destroy_buffer(VkDevice dev, GpuBuffer *b);
int      vk_eng_ensure_host_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes, VkBufferUsageFlags usage);
int      vk_eng_ensure_device_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes, VkBufferUsageFlags usage);
int      vk_eng_ensure_ssbo_host_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes);
void     vk_eng_destroy_pt_targets(VkEngine *eng);
int      vk_eng_ensure_pt_targets(VkEngine *eng, int w, int h);
void     vk_eng_update_pt_descriptors(VkEngine *eng);
void     vk_eng_destroy_targets(VkEngine *eng);
int      vk_eng_ensure_targets(VkEngine *eng, int w, int h);

// Internal helpers implemented in vk_pipelines.c
int vk_eng_create_render_passes(VkEngine *eng);
int vk_eng_create_mesh_descriptors(VkEngine *eng);
int vk_eng_create_pipelines(VkEngine *eng, const VkShaderBlobs *sh);
int vk_eng_create_pt_pipeline(VkEngine *eng, const VkShaderBlobs *sh);

// Internal helpers implemented in vk_draw.c
void vk_eng_destroy_decal_image(VkEngine *eng);
int  vk_eng_upload_decal_image_data(VkEngine *eng, const uint8_t *rgba, int w, int h);

#endif // APERTURE_VK_ENGINE_INTERNAL_H
