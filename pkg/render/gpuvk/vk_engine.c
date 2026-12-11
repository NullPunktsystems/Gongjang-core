//go:build linux && cgo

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
    GpuBuffer vbGizmo;
    GpuBuffer vbGizmoPick;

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

static void set_err(char *buf, size_t len, const char *msg) {
    if (buf && len > 0) {
        snprintf(buf, len, "%s", msg);
    }
}

static uint32_t find_mem_type(const VkEngine *eng, uint32_t typeBits, VkMemoryPropertyFlags props) {
    for (uint32_t i = 0; i < eng->memProps.memoryTypeCount; i++) {
        if ((typeBits & (1u << i)) && (eng->memProps.memoryTypes[i].propertyFlags & props) == props) {
            return i;
        }
    }
    return UINT32_MAX;
}

static void destroy_buffer(VkDevice dev, GpuBuffer *b) {
    if (b->mapped) {
        vkUnmapMemory(dev, b->mem);
        b->mapped = NULL;
    }
    if (b->buf) {
        vkDestroyBuffer(dev, b->buf, NULL);
        b->buf = VK_NULL_HANDLE;
    }
    if (b->mem) {
        vkFreeMemory(dev, b->mem, NULL);
        b->mem = VK_NULL_HANDLE;
    }
    b->capacity = 0;
    b->count = 0;
}

static int ensure_host_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes, VkBufferUsageFlags usage) {
    if (bytes == 0) {
        b->count = 0;
        return 0;
    }
    if (b->buf && b->capacity >= bytes) {
        return 0;
    }
    destroy_buffer(eng->device, b);

    VkDeviceSize allocSize = bytes;
    if (allocSize < 4096) allocSize = 4096;

    VkBufferCreateInfo bci = {0};
    bci.sType = VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO;
    bci.size = allocSize;
    bci.usage = usage;
    bci.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
    if (vkCreateBuffer(eng->device, &bci, NULL, &b->buf) != VK_SUCCESS) {
        return -1;
    }

    VkMemoryRequirements req;
    vkGetBufferMemoryRequirements(eng->device, b->buf, &req);
    uint32_t mt = UINT32_MAX;
    if (usage & VK_BUFFER_USAGE_TRANSFER_DST_BIT) {
        // CPU-readback staging buffers MUST prefer HOST_CACHED system RAM so memcpy is 20x faster than uncached WC BAR reads.
        mt = find_mem_type(eng, req.memoryTypeBits,
            VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT | VK_MEMORY_PROPERTY_HOST_CACHED_BIT);
    }
    if (mt == UINT32_MAX) {
        mt = find_mem_type(eng, req.memoryTypeBits,
            VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    }
    if (mt == UINT32_MAX) {
        destroy_buffer(eng->device, b);
        return -1;
    }

    VkMemoryAllocateInfo mai = {0};
    mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
    mai.allocationSize = req.size;
    mai.memoryTypeIndex = mt;
    if (vkAllocateMemory(eng->device, &mai, NULL, &b->mem) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    if (vkBindBufferMemory(eng->device, b->buf, b->mem, 0) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    if (vkMapMemory(eng->device, b->mem, 0, allocSize, 0, &b->mapped) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    b->capacity = allocSize;
    return 0;
}

static int ensure_device_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes, VkBufferUsageFlags usage) {
    if (bytes < 256) bytes = 256;
    if (b->buf && b->capacity >= bytes) {
        return 0;
    }
    destroy_buffer(eng->device, b);

    VkBufferCreateInfo bci = {0};
    bci.sType = VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO;
    bci.size = bytes;
    bci.usage = usage;
    bci.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
    if (vkCreateBuffer(eng->device, &bci, NULL, &b->buf) != VK_SUCCESS) {
        return -1;
    }

    VkMemoryRequirements req;
    vkGetBufferMemoryRequirements(eng->device, b->buf, &req);
    uint32_t mt = find_mem_type(eng, req.memoryTypeBits, VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT);
    if (mt == UINT32_MAX) {
        mt = find_mem_type(eng, req.memoryTypeBits, 0);
    }
    if (mt == UINT32_MAX) {
        destroy_buffer(eng->device, b);
        return -1;
    }

    VkMemoryAllocateInfo mai = {0};
    mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
    mai.allocationSize = req.size;
    mai.memoryTypeIndex = mt;
    if (vkAllocateMemory(eng->device, &mai, NULL, &b->mem) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    if (vkBindBufferMemory(eng->device, b->buf, b->mem, 0) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    b->capacity = bytes;
    return 0;
}

static int ensure_ssbo_host_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes) {
    if (bytes < 256) bytes = 256;
    if (b->buf && b->capacity >= bytes) {
        return 0;
    }
    destroy_buffer(eng->device, b);

    VkBufferCreateInfo bci = {0};
    bci.sType = VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO;
    bci.size = bytes;
    bci.usage = VK_BUFFER_USAGE_STORAGE_BUFFER_BIT;
    bci.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
    if (vkCreateBuffer(eng->device, &bci, NULL, &b->buf) != VK_SUCCESS) {
        return -1;
    }

    VkMemoryRequirements req;
    vkGetBufferMemoryRequirements(eng->device, b->buf, &req);
    // Prefer Resizable-BAR DEVICE_LOCAL + HOST_VISIBLE VRAM for high-bandwidth BVH traversal.
    uint32_t mt = find_mem_type(eng, req.memoryTypeBits,
        VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT | VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    if (mt == UINT32_MAX) {
        mt = find_mem_type(eng, req.memoryTypeBits,
            VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    }
    if (mt == UINT32_MAX) {
        destroy_buffer(eng->device, b);
        return -1;
    }

    VkMemoryAllocateInfo mai = {0};
    mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
    mai.allocationSize = req.size;
    mai.memoryTypeIndex = mt;
    if (vkAllocateMemory(eng->device, &mai, NULL, &b->mem) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    if (vkBindBufferMemory(eng->device, b->buf, b->mem, 0) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    if (vkMapMemory(eng->device, b->mem, 0, bytes, 0, &b->mapped) != VK_SUCCESS) {
        destroy_buffer(eng->device, b);
        return -1;
    }
    b->capacity = bytes;
    return 0;
}

static void destroy_pt_targets(VkEngine *eng) {
    if (!eng || !eng->device) return;
    destroy_buffer(eng->device, &eng->ssboPTAccum);
    destroy_buffer(eng->device, &eng->ssboPTGuide);
    destroy_buffer(eng->device, &eng->ssboPTOut);
    destroy_buffer(eng->device, &eng->ssboPTDenoise);
    eng->ptWidth = 0;
    eng->ptHeight = 0;
    eng->ptDescDirty = 1;
}

static int ensure_pt_targets(VkEngine *eng, int w, int h) {
    if (w < 1) w = 1;
    if (h < 1) h = 1;
    if (eng->ptWidth == w && eng->ptHeight == h && eng->ssboPTAccum.buf != VK_NULL_HANDLE) {
        return 0;
    }
    vkDeviceWaitIdle(eng->device);
    destroy_pt_targets(eng);

    VkDeviceSize pixCount = (VkDeviceSize)w * (VkDeviceSize)h;
    if (ensure_device_buffer(eng, &eng->ssboPTAccum, pixCount * 16, VK_BUFFER_USAGE_STORAGE_BUFFER_BIT) != 0) {
        goto fail;
    }
    if (ensure_device_buffer(eng, &eng->ssboPTGuide, pixCount * 16, VK_BUFFER_USAGE_STORAGE_BUFFER_BIT) != 0) {
        goto fail;
    }
    if (ensure_device_buffer(eng, &eng->ssboPTOut, pixCount * 4,
            VK_BUFFER_USAGE_STORAGE_BUFFER_BIT | VK_BUFFER_USAGE_TRANSFER_SRC_BIT) != 0) {
        goto fail;
    }
    if (ensure_device_buffer(eng, &eng->ssboPTDenoise, pixCount * 16, VK_BUFFER_USAGE_STORAGE_BUFFER_BIT) != 0) {
        goto fail;
    }
    if (ensure_host_buffer(eng, &eng->readbackBuf, pixCount * 4, VK_BUFFER_USAGE_TRANSFER_DST_BIT) != 0) {
        goto fail;
    }
    eng->ptWidth = w;
    eng->ptHeight = h;
    eng->ptDescDirty = 1;
    return 0;

fail:
    destroy_pt_targets(eng);
    return -1;
}

static void update_pt_descriptors(VkEngine *eng) {
    VkDescriptorBufferInfo infos[7] = {
        {eng->ssboBVHNodes.buf,  0, VK_WHOLE_SIZE},
        {eng->ssboPTTris.buf,    0, VK_WHOLE_SIZE},
        {eng->ssboPTAccum.buf,   0, VK_WHOLE_SIZE},
        {eng->ssboPTGuide.buf,   0, VK_WHOLE_SIZE},
        {eng->ssboPTOut.buf,     0, VK_WHOLE_SIZE},
        {eng->uboPTParams.buf,   0, sizeof(VkPTParams)},
        {eng->ssboPTDenoise.buf, 0, VK_WHOLE_SIZE},
    };
    VkWriteDescriptorSet writes[7] = {0};
    for (uint32_t i = 0; i < 7; i++) {
        writes[i].sType = VK_STRUCTURE_TYPE_WRITE_DESCRIPTOR_SET;
        writes[i].dstSet = eng->ptDescSet;
        writes[i].dstBinding = i;
        writes[i].descriptorCount = 1;
        writes[i].descriptorType = (i == 5) ? VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER : VK_DESCRIPTOR_TYPE_STORAGE_BUFFER;
        writes[i].pBufferInfo = &infos[i];
    }
    vkUpdateDescriptorSets(eng->device, 7, writes, 0, NULL);
    eng->ptDescDirty = 0;
}

static VkShaderModule create_shader_module(VkDevice dev, const uint32_t *code, size_t sizeBytes);

static int create_pt_pipeline(VkEngine *eng, const VkShaderBlobs *sh) {
    if (!eng->hasCompute || !sh->ptComp || sh->ptCompSize == 0) {
        return 0;
    }
    VkDevice dev = eng->device;

    VkDescriptorSetLayoutBinding bindings[7] = {0};
    for (uint32_t i = 0; i < 7; i++) {
        bindings[i].binding = i;
        bindings[i].descriptorType = (i == 5) ? VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER : VK_DESCRIPTOR_TYPE_STORAGE_BUFFER;
        bindings[i].descriptorCount = 1;
        bindings[i].stageFlags = VK_SHADER_STAGE_COMPUTE_BIT;
    }
    VkDescriptorSetLayoutCreateInfo dslci = {0};
    dslci.sType = VK_STRUCTURE_TYPE_DESCRIPTOR_SET_LAYOUT_CREATE_INFO;
    dslci.bindingCount = 7;
    dslci.pBindings = bindings;
    if (vkCreateDescriptorSetLayout(dev, &dslci, NULL, &eng->ptDescLayout) != VK_SUCCESS) {
        return -1;
    }

    VkDescriptorPoolSize poolSizes[2] = {
        {VK_DESCRIPTOR_TYPE_STORAGE_BUFFER, 6},
        {VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER, 1},
    };
    VkDescriptorPoolCreateInfo dpci = {0};
    dpci.sType = VK_STRUCTURE_TYPE_DESCRIPTOR_POOL_CREATE_INFO;
    dpci.maxSets = 1;
    dpci.poolSizeCount = 2;
    dpci.pPoolSizes = poolSizes;
    if (vkCreateDescriptorPool(dev, &dpci, NULL, &eng->ptDescPool) != VK_SUCCESS) {
        return -1;
    }

    VkDescriptorSetAllocateInfo dsai = {0};
    dsai.sType = VK_STRUCTURE_TYPE_DESCRIPTOR_SET_ALLOCATE_INFO;
    dsai.descriptorPool = eng->ptDescPool;
    dsai.descriptorSetCount = 1;
    dsai.pSetLayouts = &eng->ptDescLayout;
    if (vkAllocateDescriptorSets(dev, &dsai, &eng->ptDescSet) != VK_SUCCESS) {
        return -1;
    }

    VkDescriptorSetLayout ptLayouts[2] = {eng->ptDescLayout, eng->meshDescLayout};
    VkPushConstantRange pcr = {VK_SHADER_STAGE_COMPUTE_BIT, 0, sizeof(int32_t)};
    VkPipelineLayoutCreateInfo plci = {0};
    plci.sType = VK_STRUCTURE_TYPE_PIPELINE_LAYOUT_CREATE_INFO;
    plci.setLayoutCount = 2;
    plci.pSetLayouts = ptLayouts;
    plci.pushConstantRangeCount = 1;
    plci.pPushConstantRanges = &pcr;
    if (vkCreatePipelineLayout(dev, &plci, NULL, &eng->ptPipeLayout) != VK_SUCCESS) {
        return -1;
    }

    VkShaderModule ptMod = create_shader_module(dev, sh->ptComp, sh->ptCompSize);
    if (!ptMod) {
        return -1;
    }

    VkComputePipelineCreateInfo cpci = {0};
    cpci.sType = VK_STRUCTURE_TYPE_COMPUTE_PIPELINE_CREATE_INFO;
    cpci.stage.sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
    cpci.stage.stage = VK_SHADER_STAGE_COMPUTE_BIT;
    cpci.stage.module = ptMod;
    cpci.stage.pName = "main";
    cpci.layout = eng->ptPipeLayout;

    VkResult res = vkCreateComputePipelines(dev, VK_NULL_HANDLE, 1, &cpci, NULL, &eng->pipePT);
    vkDestroyShaderModule(dev, ptMod, NULL);
    if (res != VK_SUCCESS) {
        return -1;
    }

    // Allocate initial dummy SSBOs and UBO so descriptors are always valid.
    if (ensure_ssbo_host_buffer(eng, &eng->ssboBVHNodes, 256) != 0) return -1;
    if (ensure_ssbo_host_buffer(eng, &eng->ssboPTTris, 256) != 0) return -1;
    if (ensure_host_buffer(eng, &eng->uboPTParams, sizeof(VkPTParams), VK_BUFFER_USAGE_UNIFORM_BUFFER_BIT) != 0) return -1;
    eng->ptDescDirty = 1;
    return 0;
}

static int create_image_2d(
    VkEngine *eng,
    uint32_t w, uint32_t h,
    VkFormat fmt,
    VkSampleCountFlagBits samples,
    VkImageUsageFlags usage,
    VkImageAspectFlags aspect,
    VkImage *outImg,
    VkDeviceMemory *outMem,
    VkImageView *outView
) {
    VkImageCreateInfo ici = {0};
    ici.sType = VK_STRUCTURE_TYPE_IMAGE_CREATE_INFO;
    ici.imageType = VK_IMAGE_TYPE_2D;
    ici.format = fmt;
    ici.extent.width = w;
    ici.extent.height = h;
    ici.extent.depth = 1;
    ici.mipLevels = 1;
    ici.arrayLayers = 1;
    ici.samples = samples;
    ici.tiling = VK_IMAGE_TILING_OPTIMAL;
    ici.usage = usage;
    ici.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
    ici.initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;

    *outImg = VK_NULL_HANDLE;
    *outMem = VK_NULL_HANDLE;
    *outView = VK_NULL_HANDLE;

    if (vkCreateImage(eng->device, &ici, NULL, outImg) != VK_SUCCESS) {
        goto fail;
    }
    VkMemoryRequirements req;
    vkGetImageMemoryRequirements(eng->device, *outImg, &req);
    uint32_t mt = find_mem_type(eng, req.memoryTypeBits, VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT);
    if (mt == UINT32_MAX) {
        mt = find_mem_type(eng, req.memoryTypeBits, 0);
    }
    if (mt == UINT32_MAX) {
        goto fail;
    }
    VkMemoryAllocateInfo mai = {0};
    mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
    mai.allocationSize = req.size;
    mai.memoryTypeIndex = mt;
    if (vkAllocateMemory(eng->device, &mai, NULL, outMem) != VK_SUCCESS) {
        goto fail;
    }
    if (vkBindImageMemory(eng->device, *outImg, *outMem, 0) != VK_SUCCESS) {
        goto fail;
    }

    VkImageViewCreateInfo ivci = {0};
    ivci.sType = VK_STRUCTURE_TYPE_IMAGE_VIEW_CREATE_INFO;
    ivci.image = *outImg;
    ivci.viewType = VK_IMAGE_VIEW_TYPE_2D;
    ivci.format = fmt;
    ivci.subresourceRange.aspectMask = aspect;
    ivci.subresourceRange.baseMipLevel = 0;
    ivci.subresourceRange.levelCount = 1;
    ivci.subresourceRange.baseArrayLayer = 0;
    ivci.subresourceRange.layerCount = 1;
    if (vkCreateImageView(eng->device, &ivci, NULL, outView) != VK_SUCCESS) {
        goto fail;
    }
    return 0;

fail:
    if (*outView != VK_NULL_HANDLE) { vkDestroyImageView(eng->device, *outView, NULL); *outView = VK_NULL_HANDLE; }
    if (*outImg != VK_NULL_HANDLE)  { vkDestroyImage(eng->device, *outImg, NULL);      *outImg = VK_NULL_HANDLE; }
    if (*outMem != VK_NULL_HANDLE)  { vkFreeMemory(eng->device, *outMem, NULL);        *outMem = VK_NULL_HANDLE; }
    return -1;
}

static void destroy_targets(VkEngine *eng) {
    VkDevice dev = eng->device;
    if (!dev) return;

    if (eng->mainFB) { vkDestroyFramebuffer(dev, eng->mainFB, NULL); eng->mainFB = VK_NULL_HANDLE; }
    if (eng->pickFB) { vkDestroyFramebuffer(dev, eng->pickFB, NULL); eng->pickFB = VK_NULL_HANDLE; }

    if (eng->msaaColorView) { vkDestroyImageView(dev, eng->msaaColorView, NULL); eng->msaaColorView = VK_NULL_HANDLE; }
    if (eng->msaaColorImg)  { vkDestroyImage(dev, eng->msaaColorImg, NULL); eng->msaaColorImg = VK_NULL_HANDLE; }
    if (eng->msaaColorMem)  { vkFreeMemory(dev, eng->msaaColorMem, NULL); eng->msaaColorMem = VK_NULL_HANDLE; }

    if (eng->msaaDepthView) { vkDestroyImageView(dev, eng->msaaDepthView, NULL); eng->msaaDepthView = VK_NULL_HANDLE; }
    if (eng->msaaDepthImg)  { vkDestroyImage(dev, eng->msaaDepthImg, NULL); eng->msaaDepthImg = VK_NULL_HANDLE; }
    if (eng->msaaDepthMem)  { vkFreeMemory(dev, eng->msaaDepthMem, NULL); eng->msaaDepthMem = VK_NULL_HANDLE; }

    if (eng->resolveView) { vkDestroyImageView(dev, eng->resolveView, NULL); eng->resolveView = VK_NULL_HANDLE; }
    if (eng->resolveImg)  { vkDestroyImage(dev, eng->resolveImg, NULL); eng->resolveImg = VK_NULL_HANDLE; }
    if (eng->resolveMem)  { vkFreeMemory(dev, eng->resolveMem, NULL); eng->resolveMem = VK_NULL_HANDLE; }

    if (eng->pickView) { vkDestroyImageView(dev, eng->pickView, NULL); eng->pickView = VK_NULL_HANDLE; }
    if (eng->pickImg)  { vkDestroyImage(dev, eng->pickImg, NULL); eng->pickImg = VK_NULL_HANDLE; }
    if (eng->pickMem)  { vkFreeMemory(dev, eng->pickMem, NULL); eng->pickMem = VK_NULL_HANDLE; }

    if (eng->pickDepthView) { vkDestroyImageView(dev, eng->pickDepthView, NULL); eng->pickDepthView = VK_NULL_HANDLE; }
    if (eng->pickDepthImg)  { vkDestroyImage(dev, eng->pickDepthImg, NULL); eng->pickDepthImg = VK_NULL_HANDLE; }
    if (eng->pickDepthMem)  { vkFreeMemory(dev, eng->pickDepthMem, NULL); eng->pickDepthMem = VK_NULL_HANDLE; }

    eng->width = 0;
    eng->height = 0;
}

static int ensure_targets(VkEngine *eng, int w, int h) {
    if (w < 1) w = 1;
    if (h < 1) h = 1;
    if (eng->width == w && eng->height == h && eng->mainFB != VK_NULL_HANDLE) {
        return 0;
    }

    vkDeviceWaitIdle(eng->device);
    destroy_targets(eng);

    if (eng->msaaSamples > VK_SAMPLE_COUNT_1_BIT) {
        if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R8G8B8A8_UNORM,
                eng->msaaSamples, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSIENT_ATTACHMENT_BIT,
                VK_IMAGE_ASPECT_COLOR_BIT, &eng->msaaColorImg, &eng->msaaColorMem, &eng->msaaColorView) != 0) {
            // Retry without transient flag if driver dislikes it
            if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R8G8B8A8_UNORM,
                    eng->msaaSamples, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT,
                    VK_IMAGE_ASPECT_COLOR_BIT, &eng->msaaColorImg, &eng->msaaColorMem, &eng->msaaColorView) != 0) {
                goto fail;
            }
        }
    }

    if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_D32_SFLOAT,
            eng->msaaSamples, VK_IMAGE_USAGE_DEPTH_STENCIL_ATTACHMENT_BIT,
            VK_IMAGE_ASPECT_DEPTH_BIT, &eng->msaaDepthImg, &eng->msaaDepthMem, &eng->msaaDepthView) != 0) {
        goto fail;
    }

    if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R8G8B8A8_UNORM,
            VK_SAMPLE_COUNT_1_BIT, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSFER_SRC_BIT,
            VK_IMAGE_ASPECT_COLOR_BIT, &eng->resolveImg, &eng->resolveMem, &eng->resolveView) != 0) {
        goto fail;
    }

    VkImageView mainAtts[3];
    uint32_t mainAttCount = 0;
    if (eng->msaaSamples > VK_SAMPLE_COUNT_1_BIT) {
        mainAtts[0] = eng->msaaColorView;
        mainAtts[1] = eng->msaaDepthView;
        mainAtts[2] = eng->resolveView;
        mainAttCount = 3;
    } else {
        mainAtts[0] = eng->resolveView;
        mainAtts[1] = eng->msaaDepthView;
        mainAttCount = 2;
    }

    VkFramebufferCreateInfo fbci = {0};
    fbci.sType = VK_STRUCTURE_TYPE_FRAMEBUFFER_CREATE_INFO;
    fbci.renderPass = eng->mainRenderPass;
    fbci.attachmentCount = mainAttCount;
    fbci.pAttachments = mainAtts;
    fbci.width = (uint32_t)w;
    fbci.height = (uint32_t)h;
    fbci.layers = 1;
    if (vkCreateFramebuffer(eng->device, &fbci, NULL, &eng->mainFB) != VK_SUCCESS) {
        goto fail;
    }

    if (ensure_host_buffer(eng, &eng->readbackBuf, (VkDeviceSize)w * (VkDeviceSize)h * 4,
            VK_BUFFER_USAGE_TRANSFER_DST_BIT) != 0) {
        goto fail;
    }

    // Pick targets (1x R32_UINT + D32_SFLOAT)
    if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R32_UINT,
            VK_SAMPLE_COUNT_1_BIT, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSFER_SRC_BIT,
            VK_IMAGE_ASPECT_COLOR_BIT, &eng->pickImg, &eng->pickMem, &eng->pickView) != 0) {
        goto fail;
    }
    if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_D32_SFLOAT,
            VK_SAMPLE_COUNT_1_BIT, VK_IMAGE_USAGE_DEPTH_STENCIL_ATTACHMENT_BIT,
            VK_IMAGE_ASPECT_DEPTH_BIT, &eng->pickDepthImg, &eng->pickDepthMem, &eng->pickDepthView) != 0) {
        goto fail;
    }

    VkImageView pickAtts[2] = { eng->pickView, eng->pickDepthView };
    VkFramebufferCreateInfo pfbci = {0};
    pfbci.sType = VK_STRUCTURE_TYPE_FRAMEBUFFER_CREATE_INFO;
    pfbci.renderPass = eng->pickRenderPass;
    pfbci.attachmentCount = 2;
    pfbci.pAttachments = pickAtts;
    pfbci.width = (uint32_t)w;
    pfbci.height = (uint32_t)h;
    pfbci.layers = 1;
    if (vkCreateFramebuffer(eng->device, &pfbci, NULL, &eng->pickFB) != VK_SUCCESS) {
        goto fail;
    }

    if (ensure_host_buffer(eng, &eng->pickReadbackBuf, 64, VK_BUFFER_USAGE_TRANSFER_DST_BIT) != 0) {
        goto fail;
    }

    eng->width = w;
    eng->height = h;
    return 0;

fail:
    destroy_targets(eng);
    return -1;
}

static VkShaderModule create_shader_module(VkDevice dev, const uint32_t *code, size_t sizeBytes) {
    VkShaderModuleCreateInfo ci = {0};
    ci.sType = VK_STRUCTURE_TYPE_SHADER_MODULE_CREATE_INFO;
    ci.codeSize = sizeBytes;
    ci.pCode = code;
    VkShaderModule mod = VK_NULL_HANDLE;
    if (vkCreateShaderModule(dev, &ci, NULL, &mod) != VK_SUCCESS) {
        return VK_NULL_HANDLE;
    }
    return mod;
}

static int create_render_passes(VkEngine *eng) {
    // Main render pass
    if (eng->msaaSamples > VK_SAMPLE_COUNT_1_BIT) {
        VkAttachmentDescription atts[3] = {0};
        // 0: MSAA color
        atts[0].format = VK_FORMAT_R8G8B8A8_UNORM;
        atts[0].samples = eng->msaaSamples;
        atts[0].loadOp = VK_ATTACHMENT_LOAD_OP_DONT_CARE;
        atts[0].storeOp = VK_ATTACHMENT_STORE_OP_DONT_CARE;
        atts[0].stencilLoadOp = VK_ATTACHMENT_LOAD_OP_DONT_CARE;
        atts[0].stencilStoreOp = VK_ATTACHMENT_STORE_OP_DONT_CARE;
        atts[0].initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        atts[0].finalLayout = VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL;
        // 1: MSAA depth
        atts[1].format = VK_FORMAT_D32_SFLOAT;
        atts[1].samples = eng->msaaSamples;
        atts[1].loadOp = VK_ATTACHMENT_LOAD_OP_CLEAR;
        atts[1].storeOp = VK_ATTACHMENT_STORE_OP_DONT_CARE;
        atts[1].stencilLoadOp = VK_ATTACHMENT_LOAD_OP_DONT_CARE;
        atts[1].stencilStoreOp = VK_ATTACHMENT_STORE_OP_DONT_CARE;
        atts[1].initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        atts[1].finalLayout = VK_IMAGE_LAYOUT_DEPTH_STENCIL_ATTACHMENT_OPTIMAL;
        // 2: Resolve color -> TRANSFER_SRC_OPTIMAL
        atts[2].format = VK_FORMAT_R8G8B8A8_UNORM;
        atts[2].samples = VK_SAMPLE_COUNT_1_BIT;
        atts[2].loadOp = VK_ATTACHMENT_LOAD_OP_DONT_CARE;
        atts[2].storeOp = VK_ATTACHMENT_STORE_OP_STORE;
        atts[2].stencilLoadOp = VK_ATTACHMENT_LOAD_OP_DONT_CARE;
        atts[2].stencilStoreOp = VK_ATTACHMENT_STORE_OP_DONT_CARE;
        atts[2].initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        atts[2].finalLayout = VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL;

        VkAttachmentReference colorRef   = {0, VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL};
        VkAttachmentReference depthRef   = {1, VK_IMAGE_LAYOUT_DEPTH_STENCIL_ATTACHMENT_OPTIMAL};
        VkAttachmentReference resolveRef = {2, VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL};

        VkSubpassDescription subpass = {0};
        subpass.pipelineBindPoint = VK_PIPELINE_BIND_POINT_GRAPHICS;
        subpass.colorAttachmentCount = 1;
        subpass.pColorAttachments = &colorRef;
        subpass.pResolveAttachments = &resolveRef;
        subpass.pDepthStencilAttachment = &depthRef;

        VkSubpassDependency deps[2] = {0};
        deps[0].srcSubpass = VK_SUBPASS_EXTERNAL;
        deps[0].dstSubpass = 0;
        deps[0].srcStageMask = VK_PIPELINE_STAGE_TRANSFER_BIT;
        deps[0].dstStageMask = VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT | VK_PIPELINE_STAGE_EARLY_FRAGMENT_TESTS_BIT;
        deps[0].srcAccessMask = 0;
        deps[0].dstAccessMask = VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT | VK_ACCESS_DEPTH_STENCIL_ATTACHMENT_WRITE_BIT;

        deps[1].srcSubpass = 0;
        deps[1].dstSubpass = VK_SUBPASS_EXTERNAL;
        deps[1].srcStageMask = VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT;
        deps[1].dstStageMask = VK_PIPELINE_STAGE_TRANSFER_BIT;
        deps[1].srcAccessMask = VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT;
        deps[1].dstAccessMask = VK_ACCESS_TRANSFER_READ_BIT;

        VkRenderPassCreateInfo rpci = {0};
        rpci.sType = VK_STRUCTURE_TYPE_RENDER_PASS_CREATE_INFO;
        rpci.attachmentCount = 3;
        rpci.pAttachments = atts;
        rpci.subpassCount = 1;
        rpci.pSubpasses = &subpass;
        rpci.dependencyCount = 2;
        rpci.pDependencies = deps;
        if (vkCreateRenderPass(eng->device, &rpci, NULL, &eng->mainRenderPass) != VK_SUCCESS) {
            return -1;
        }
    } else {
        VkAttachmentDescription atts[2] = {0};
        atts[0].format = VK_FORMAT_R8G8B8A8_UNORM;
        atts[0].samples = VK_SAMPLE_COUNT_1_BIT;
        atts[0].loadOp = VK_ATTACHMENT_LOAD_OP_DONT_CARE;
        atts[0].storeOp = VK_ATTACHMENT_STORE_OP_STORE;
        atts[0].initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        atts[0].finalLayout = VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL;

        atts[1].format = VK_FORMAT_D32_SFLOAT;
        atts[1].samples = VK_SAMPLE_COUNT_1_BIT;
        atts[1].loadOp = VK_ATTACHMENT_LOAD_OP_CLEAR;
        atts[1].storeOp = VK_ATTACHMENT_STORE_OP_DONT_CARE;
        atts[1].initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        atts[1].finalLayout = VK_IMAGE_LAYOUT_DEPTH_STENCIL_ATTACHMENT_OPTIMAL;

        VkAttachmentReference colorRef = {0, VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL};
        VkAttachmentReference depthRef = {1, VK_IMAGE_LAYOUT_DEPTH_STENCIL_ATTACHMENT_OPTIMAL};

        VkSubpassDescription subpass = {0};
        subpass.pipelineBindPoint = VK_PIPELINE_BIND_POINT_GRAPHICS;
        subpass.colorAttachmentCount = 1;
        subpass.pColorAttachments = &colorRef;
        subpass.pDepthStencilAttachment = &depthRef;

        VkSubpassDependency dep = {0};
        dep.srcSubpass = 0;
        dep.dstSubpass = VK_SUBPASS_EXTERNAL;
        dep.srcStageMask = VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT;
        dep.dstStageMask = VK_PIPELINE_STAGE_TRANSFER_BIT;
        dep.srcAccessMask = VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT;
        dep.dstAccessMask = VK_ACCESS_TRANSFER_READ_BIT;

        VkRenderPassCreateInfo rpci = {0};
        rpci.sType = VK_STRUCTURE_TYPE_RENDER_PASS_CREATE_INFO;
        rpci.attachmentCount = 2;
        rpci.pAttachments = atts;
        rpci.subpassCount = 1;
        rpci.pSubpasses = &subpass;
        rpci.dependencyCount = 1;
        rpci.pDependencies = &dep;
        if (vkCreateRenderPass(eng->device, &rpci, NULL, &eng->mainRenderPass) != VK_SUCCESS) {
            return -1;
        }
    }

    // Pick render pass (1x R32_UINT + D32_SFLOAT)
    {
        VkAttachmentDescription atts[2] = {0};
        atts[0].format = VK_FORMAT_R32_UINT;
        atts[0].samples = VK_SAMPLE_COUNT_1_BIT;
        atts[0].loadOp = VK_ATTACHMENT_LOAD_OP_CLEAR;
        atts[0].storeOp = VK_ATTACHMENT_STORE_OP_STORE;
        atts[0].initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        atts[0].finalLayout = VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL;

        atts[1].format = VK_FORMAT_D32_SFLOAT;
        atts[1].samples = VK_SAMPLE_COUNT_1_BIT;
        atts[1].loadOp = VK_ATTACHMENT_LOAD_OP_CLEAR;
        atts[1].storeOp = VK_ATTACHMENT_STORE_OP_DONT_CARE;
        atts[1].initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        atts[1].finalLayout = VK_IMAGE_LAYOUT_DEPTH_STENCIL_ATTACHMENT_OPTIMAL;

        VkAttachmentReference colorRef = {0, VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL};
        VkAttachmentReference depthRef = {1, VK_IMAGE_LAYOUT_DEPTH_STENCIL_ATTACHMENT_OPTIMAL};

        VkSubpassDescription subpass = {0};
        subpass.pipelineBindPoint = VK_PIPELINE_BIND_POINT_GRAPHICS;
        subpass.colorAttachmentCount = 1;
        subpass.pColorAttachments = &colorRef;
        subpass.pDepthStencilAttachment = &depthRef;

        VkSubpassDependency dep = {0};
        dep.srcSubpass = 0;
        dep.dstSubpass = VK_SUBPASS_EXTERNAL;
        dep.srcStageMask = VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT;
        dep.dstStageMask = VK_PIPELINE_STAGE_TRANSFER_BIT;
        dep.srcAccessMask = VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT;
        dep.dstAccessMask = VK_ACCESS_TRANSFER_READ_BIT;

        VkRenderPassCreateInfo rpci = {0};
        rpci.sType = VK_STRUCTURE_TYPE_RENDER_PASS_CREATE_INFO;
        rpci.attachmentCount = 2;
        rpci.pAttachments = atts;
        rpci.subpassCount = 1;
        rpci.pSubpasses = &subpass;
        rpci.dependencyCount = 1;
        rpci.pDependencies = &dep;
        if (vkCreateRenderPass(eng->device, &rpci, NULL, &eng->pickRenderPass) != VK_SUCCESS) {
            return -1;
        }
    }
    return 0;
}

static int create_pipelines(VkEngine *eng, const VkShaderBlobs *sh) {
    VkDevice dev = eng->device;

    // Pipeline layouts
    {
        VkPushConstantRange pcr = {VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(BgPushConst)};
        VkPipelineLayoutCreateInfo lci = {0};
        lci.sType = VK_STRUCTURE_TYPE_PIPELINE_LAYOUT_CREATE_INFO;
        lci.pushConstantRangeCount = 1;
        lci.pPushConstantRanges = &pcr;
        if (vkCreatePipelineLayout(dev, &lci, NULL, &eng->bgLayout) != VK_SUCCESS) return -1;
    }
    {
        VkPushConstantRange pcr = {VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(MeshPushConst)};
        VkPipelineLayoutCreateInfo lci = {0};
        lci.sType = VK_STRUCTURE_TYPE_PIPELINE_LAYOUT_CREATE_INFO;
        lci.setLayoutCount = 1;
        lci.pSetLayouts = &eng->meshDescLayout;
        lci.pushConstantRangeCount = 1;
        lci.pPushConstantRanges = &pcr;
        if (vkCreatePipelineLayout(dev, &lci, NULL, &eng->meshLayout) != VK_SUCCESS) return -1;
    }
    {
        VkPushConstantRange pcr = {VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(LinePushConst)};
        VkPipelineLayoutCreateInfo lci = {0};
        lci.sType = VK_STRUCTURE_TYPE_PIPELINE_LAYOUT_CREATE_INFO;
        lci.pushConstantRangeCount = 1;
        lci.pPushConstantRanges = &pcr;
        if (vkCreatePipelineLayout(dev, &lci, NULL, &eng->lineLayout) != VK_SUCCESS) return -1;
    }

    VkShaderModule bgV   = create_shader_module(dev, sh->bgVert, sh->bgVertSize);
    VkShaderModule bgF   = create_shader_module(dev, sh->bgFrag, sh->bgFragSize);
    VkShaderModule meshV = create_shader_module(dev, sh->meshVert, sh->meshVertSize);
    VkShaderModule meshF = create_shader_module(dev, sh->meshFrag, sh->meshFragSize);
    VkShaderModule lineV = create_shader_module(dev, sh->lineVert, sh->lineVertSize);
    VkShaderModule lineF = create_shader_module(dev, sh->lineFrag, sh->lineFragSize);
    VkShaderModule pickV = create_shader_module(dev, sh->pickVert, sh->pickVertSize);
    VkShaderModule pickF = create_shader_module(dev, sh->pickFrag, sh->pickFragSize);

    if (!bgV || !bgF || !meshV || !meshF || !lineV || !lineF || !pickV || !pickF) {
        goto fail_shaders;
    }

    VkDynamicState dynStates[2] = {VK_DYNAMIC_STATE_VIEWPORT, VK_DYNAMIC_STATE_SCISSOR};
    VkPipelineDynamicStateCreateInfo dynInfo = {0};
    dynInfo.sType = VK_STRUCTURE_TYPE_PIPELINE_DYNAMIC_STATE_CREATE_INFO;
    dynInfo.dynamicStateCount = 2;
    dynInfo.pDynamicStates = dynStates;

    VkPipelineViewportStateCreateInfo vpInfo = {0};
    vpInfo.sType = VK_STRUCTURE_TYPE_PIPELINE_VIEWPORT_STATE_CREATE_INFO;
    vpInfo.viewportCount = 1;
    vpInfo.scissorCount = 1;

    VkPipelineMultisampleStateCreateInfo msaaInfo = {0};
    msaaInfo.sType = VK_STRUCTURE_TYPE_PIPELINE_MULTISAMPLE_STATE_CREATE_INFO;
    msaaInfo.rasterizationSamples = eng->msaaSamples;

    VkPipelineMultisampleStateCreateInfo singleInfo = {0};
    singleInfo.sType = VK_STRUCTURE_TYPE_PIPELINE_MULTISAMPLE_STATE_CREATE_INFO;
    singleInfo.rasterizationSamples = VK_SAMPLE_COUNT_1_BIT;

    VkPipelineColorBlendAttachmentState blendOff = {0};
    blendOff.colorWriteMask = VK_COLOR_COMPONENT_R_BIT | VK_COLOR_COMPONENT_G_BIT | VK_COLOR_COMPONENT_B_BIT | VK_COLOR_COMPONENT_A_BIT;
    blendOff.blendEnable = VK_FALSE;

    VkPipelineColorBlendAttachmentState blendAlpha = {0};
    blendAlpha.colorWriteMask = VK_COLOR_COMPONENT_R_BIT | VK_COLOR_COMPONENT_G_BIT | VK_COLOR_COMPONENT_B_BIT | VK_COLOR_COMPONENT_A_BIT;
    blendAlpha.blendEnable = VK_TRUE;
    blendAlpha.srcColorBlendFactor = VK_BLEND_FACTOR_SRC_ALPHA;
    blendAlpha.dstColorBlendFactor = VK_BLEND_FACTOR_ONE_MINUS_SRC_ALPHA;
    blendAlpha.colorBlendOp = VK_BLEND_OP_ADD;
    blendAlpha.srcAlphaBlendFactor = VK_BLEND_FACTOR_ONE;
    blendAlpha.dstAlphaBlendFactor = VK_BLEND_FACTOR_ONE_MINUS_SRC_ALPHA;
    blendAlpha.alphaBlendOp = VK_BLEND_OP_ADD;

    VkPipelineColorBlendStateCreateInfo cbOff = {0};
    cbOff.sType = VK_STRUCTURE_TYPE_PIPELINE_COLOR_BLEND_STATE_CREATE_INFO;
    cbOff.attachmentCount = 1;
    cbOff.pAttachments = &blendOff;

    VkPipelineColorBlendStateCreateInfo cbAlpha = {0};
    cbAlpha.sType = VK_STRUCTURE_TYPE_PIPELINE_COLOR_BLEND_STATE_CREATE_INFO;
    cbAlpha.attachmentCount = 1;
    cbAlpha.pAttachments = &blendAlpha;

    // 1. Background pipeline
    {
        VkPipelineShaderStageCreateInfo stages[2] = {0};
        stages[0].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[0].stage = VK_SHADER_STAGE_VERTEX_BIT;
        stages[0].module = bgV;
        stages[0].pName = "main";
        stages[1].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[1].stage = VK_SHADER_STAGE_FRAGMENT_BIT;
        stages[1].module = bgF;
        stages[1].pName = "main";

        VkPipelineVertexInputStateCreateInfo vi = {0};
        vi.sType = VK_STRUCTURE_TYPE_PIPELINE_VERTEX_INPUT_STATE_CREATE_INFO;

        VkPipelineInputAssemblyStateCreateInfo ia = {0};
        ia.sType = VK_STRUCTURE_TYPE_PIPELINE_INPUT_ASSEMBLY_STATE_CREATE_INFO;
        ia.topology = VK_PRIMITIVE_TOPOLOGY_TRIANGLE_LIST;

        VkPipelineRasterizationStateCreateInfo rs = {0};
        rs.sType = VK_STRUCTURE_TYPE_PIPELINE_RASTERIZATION_STATE_CREATE_INFO;
        rs.polygonMode = VK_POLYGON_MODE_FILL;
        rs.cullMode = VK_CULL_MODE_NONE;
        rs.frontFace = VK_FRONT_FACE_COUNTER_CLOCKWISE;
        rs.lineWidth = 1.0f;

        VkPipelineDepthStencilStateCreateInfo ds = {0};
        ds.sType = VK_STRUCTURE_TYPE_PIPELINE_DEPTH_STENCIL_STATE_CREATE_INFO;
        ds.depthTestEnable = VK_FALSE;
        ds.depthWriteEnable = VK_FALSE;

        VkGraphicsPipelineCreateInfo gpci = {0};
        gpci.sType = VK_STRUCTURE_TYPE_GRAPHICS_PIPELINE_CREATE_INFO;
        gpci.stageCount = 2;
        gpci.pStages = stages;
        gpci.pVertexInputState = &vi;
        gpci.pInputAssemblyState = &ia;
        gpci.pViewportState = &vpInfo;
        gpci.pRasterizationState = &rs;
        gpci.pMultisampleState = &msaaInfo;
        gpci.pDepthStencilState = &ds;
        gpci.pColorBlendState = &cbOff;
        gpci.pDynamicState = &dynInfo;
        gpci.layout = eng->bgLayout;
        gpci.renderPass = eng->mainRenderPass;
        gpci.subpass = 0;

        if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipeBg) != VK_SUCCESS) {
            goto fail_shaders;
        }
    }

    // Mesh vertex input description (shared by opaque, wire, translucent, pick)
    VkVertexInputBindingDescription meshBind = {0, sizeof(VkMeshVertex), VK_VERTEX_INPUT_RATE_VERTEX};
    VkVertexInputAttributeDescription meshAttrs[6] = {
        {0, 0, VK_FORMAT_R32G32B32_SFLOAT,    offsetof(VkMeshVertex, px)},
        {1, 0, VK_FORMAT_R32G32B32_SFLOAT,    offsetof(VkMeshVertex, nx)},
        {2, 0, VK_FORMAT_R32G32B32A32_SFLOAT, offsetof(VkMeshVertex, r)},
        {3, 0, VK_FORMAT_R32G32B32A32_SFLOAT, offsetof(VkMeshVertex, met)},
        {4, 0, VK_FORMAT_R32G32B32A32_SFLOAT, offsetof(VkMeshVertex, rr)},
        {5, 0, VK_FORMAT_R32_UINT,            offsetof(VkMeshVertex, pickID)},
    };
    VkPipelineVertexInputStateCreateInfo meshVI = {0};
    meshVI.sType = VK_STRUCTURE_TYPE_PIPELINE_VERTEX_INPUT_STATE_CREATE_INFO;
    meshVI.vertexBindingDescriptionCount = 1;
    meshVI.pVertexBindingDescriptions = &meshBind;
    meshVI.vertexAttributeDescriptionCount = 6;
    meshVI.pVertexAttributeDescriptions = meshAttrs;

    VkPipelineInputAssemblyStateCreateInfo triIA = {0};
    triIA.sType = VK_STRUCTURE_TYPE_PIPELINE_INPUT_ASSEMBLY_STATE_CREATE_INFO;
    triIA.topology = VK_PRIMITIVE_TOPOLOGY_TRIANGLE_LIST;

    // 2. Mesh opaque + translucent + wire pipelines
    {
        VkPipelineShaderStageCreateInfo stages[2] = {0};
        stages[0].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[0].stage = VK_SHADER_STAGE_VERTEX_BIT;
        stages[0].module = meshV;
        stages[0].pName = "main";
        stages[1].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[1].stage = VK_SHADER_STAGE_FRAGMENT_BIT;
        stages[1].module = meshF;
        stages[1].pName = "main";

        VkPipelineRasterizationStateCreateInfo rs = {0};
        rs.sType = VK_STRUCTURE_TYPE_PIPELINE_RASTERIZATION_STATE_CREATE_INFO;
        rs.polygonMode = VK_POLYGON_MODE_FILL;
        rs.cullMode = VK_CULL_MODE_NONE;
        rs.frontFace = VK_FRONT_FACE_COUNTER_CLOCKWISE;
        rs.lineWidth = 1.0f;

        VkPipelineDepthStencilStateCreateInfo ds = {0};
        ds.sType = VK_STRUCTURE_TYPE_PIPELINE_DEPTH_STENCIL_STATE_CREATE_INFO;
        ds.depthTestEnable = VK_TRUE;
        ds.depthWriteEnable = VK_TRUE;
        ds.depthCompareOp = VK_COMPARE_OP_LESS_OR_EQUAL;

        VkGraphicsPipelineCreateInfo gpci = {0};
        gpci.sType = VK_STRUCTURE_TYPE_GRAPHICS_PIPELINE_CREATE_INFO;
        gpci.stageCount = 2;
        gpci.pStages = stages;
        gpci.pVertexInputState = &meshVI;
        gpci.pInputAssemblyState = &triIA;
        gpci.pViewportState = &vpInfo;
        gpci.pRasterizationState = &rs;
        gpci.pMultisampleState = &msaaInfo;
        gpci.pDepthStencilState = &ds;
        gpci.pColorBlendState = &cbOff;
        gpci.pDynamicState = &dynInfo;
        gpci.layout = eng->meshLayout;
        gpci.renderPass = eng->mainRenderPass;

        if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipeMeshOpaque) != VK_SUCCESS) {
            goto fail_shaders;
        }

        // Translucent mesh two-pass (depth test ON, depth write OFF, alpha blend ON):
        // Pass 1 renders back faces (cull front), Pass 2 renders front faces (cull back)
        // to eliminate self-interleaving zebra artifacts on translucent canopies.
        ds.depthWriteEnable = VK_FALSE;
        gpci.pColorBlendState = &cbAlpha;
        rs.cullMode = VK_CULL_MODE_FRONT_BIT;
        if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipeMeshTranslucentBack) != VK_SUCCESS) {
            goto fail_shaders;
        }
        rs.cullMode = VK_CULL_MODE_BACK_BIT;
        if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipeMeshTranslucentFront) != VK_SUCCESS) {
            goto fail_shaders;
        }
        rs.cullMode = VK_CULL_MODE_NONE;

        // Wireframe HLR overlay (if fillModeNonSolid supported)
        if (eng->hasWireMode) {
            rs.polygonMode = VK_POLYGON_MODE_LINE;
            rs.depthBiasEnable = VK_TRUE;
            rs.depthBiasConstantFactor = -1.5f;
            rs.depthBiasSlopeFactor = -1.5f;
            if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipeMeshWire) != VK_SUCCESS) {
                goto fail_shaders;
            }
        }
    }

    // 3. Line pipelines (4x MSAA ground grid, axes, streamlines, Mach cones, active loop)
    {
        VkVertexInputBindingDescription lineBind = {0, sizeof(VkLineVertex), VK_VERTEX_INPUT_RATE_VERTEX};
        VkVertexInputAttributeDescription lineAttrs[3] = {
            {0, 0, VK_FORMAT_R32G32B32_SFLOAT,    offsetof(VkLineVertex, px)},
            {1, 0, VK_FORMAT_R32G32B32A32_SFLOAT, offsetof(VkLineVertex, r)},
            {2, 0, VK_FORMAT_R32_SFLOAT,          offsetof(VkLineVertex, fadeRadius)},
        };
        VkPipelineVertexInputStateCreateInfo lineVI = {0};
        lineVI.sType = VK_STRUCTURE_TYPE_PIPELINE_VERTEX_INPUT_STATE_CREATE_INFO;
        lineVI.vertexBindingDescriptionCount = 1;
        lineVI.pVertexBindingDescriptions = &lineBind;
        lineVI.vertexAttributeDescriptionCount = 3;
        lineVI.pVertexAttributeDescriptions = lineAttrs;

        VkPipelineInputAssemblyStateCreateInfo lineIA = {0};
        lineIA.sType = VK_STRUCTURE_TYPE_PIPELINE_INPUT_ASSEMBLY_STATE_CREATE_INFO;
        lineIA.topology = VK_PRIMITIVE_TOPOLOGY_LINE_LIST;

        VkPipelineShaderStageCreateInfo stages[2] = {0};
        stages[0].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[0].stage = VK_SHADER_STAGE_VERTEX_BIT;
        stages[0].module = lineV;
        stages[0].pName = "main";
        stages[1].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[1].stage = VK_SHADER_STAGE_FRAGMENT_BIT;
        stages[1].module = lineF;
        stages[1].pName = "main";

        VkPipelineRasterizationStateCreateInfo rs = {0};
        rs.sType = VK_STRUCTURE_TYPE_PIPELINE_RASTERIZATION_STATE_CREATE_INFO;
        rs.polygonMode = VK_POLYGON_MODE_FILL;
        rs.cullMode = VK_CULL_MODE_NONE;
        rs.frontFace = VK_FRONT_FACE_COUNTER_CLOCKWISE;
        rs.lineWidth = 1.0f;

        VkPipelineDepthStencilStateCreateInfo ds = {0};
        ds.sType = VK_STRUCTURE_TYPE_PIPELINE_DEPTH_STENCIL_STATE_CREATE_INFO;
        ds.depthTestEnable = VK_TRUE;
        ds.depthWriteEnable = VK_FALSE;
        ds.depthCompareOp = VK_COMPARE_OP_LESS_OR_EQUAL;

        VkGraphicsPipelineCreateInfo gpci = {0};
        gpci.sType = VK_STRUCTURE_TYPE_GRAPHICS_PIPELINE_CREATE_INFO;
        gpci.stageCount = 2;
        gpci.pStages = stages;
        gpci.pVertexInputState = &lineVI;
        gpci.pInputAssemblyState = &lineIA;
        gpci.pViewportState = &vpInfo;
        gpci.pRasterizationState = &rs;
        gpci.pMultisampleState = &msaaInfo;
        gpci.pDepthStencilState = &ds;
        gpci.pColorBlendState = &cbAlpha;
        gpci.pDynamicState = &dynInfo;
        gpci.layout = eng->lineLayout;
        gpci.renderPass = eng->mainRenderPass;

        if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipeLine) != VK_SUCCESS) {
            goto fail_shaders;
        }
        ds.depthTestEnable = VK_FALSE;
        if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipeLineNoDepth) != VK_SUCCESS) {
            goto fail_shaders;
        }
    }

    // 4. Pick pipeline (1x R32_UINT)
    {
        VkPipelineShaderStageCreateInfo stages[2] = {0};
        stages[0].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[0].stage = VK_SHADER_STAGE_VERTEX_BIT;
        stages[0].module = pickV;
        stages[0].pName = "main";
        stages[1].sType = VK_STRUCTURE_TYPE_PIPELINE_SHADER_STAGE_CREATE_INFO;
        stages[1].stage = VK_SHADER_STAGE_FRAGMENT_BIT;
        stages[1].module = pickF;
        stages[1].pName = "main";

        VkPipelineRasterizationStateCreateInfo rs = {0};
        rs.sType = VK_STRUCTURE_TYPE_PIPELINE_RASTERIZATION_STATE_CREATE_INFO;
        rs.polygonMode = VK_POLYGON_MODE_FILL;
        rs.cullMode = VK_CULL_MODE_NONE;
        rs.frontFace = VK_FRONT_FACE_COUNTER_CLOCKWISE;
        rs.lineWidth = 1.0f;

        VkPipelineDepthStencilStateCreateInfo ds = {0};
        ds.sType = VK_STRUCTURE_TYPE_PIPELINE_DEPTH_STENCIL_STATE_CREATE_INFO;
        ds.depthTestEnable = VK_TRUE;
        ds.depthWriteEnable = VK_TRUE;
        ds.depthCompareOp = VK_COMPARE_OP_LESS_OR_EQUAL;

        VkGraphicsPipelineCreateInfo gpci = {0};
        gpci.sType = VK_STRUCTURE_TYPE_GRAPHICS_PIPELINE_CREATE_INFO;
        gpci.stageCount = 2;
        gpci.pStages = stages;
        gpci.pVertexInputState = &meshVI;
        gpci.pInputAssemblyState = &triIA;
        gpci.pViewportState = &vpInfo;
        gpci.pRasterizationState = &rs;
        gpci.pMultisampleState = &singleInfo;
        gpci.pDepthStencilState = &ds;
        gpci.pColorBlendState = &cbOff;
        gpci.pDynamicState = &dynInfo;
        gpci.layout = eng->meshLayout;
        gpci.renderPass = eng->pickRenderPass;

        if (vkCreateGraphicsPipelines(dev, VK_NULL_HANDLE, 1, &gpci, NULL, &eng->pipePick) != VK_SUCCESS) {
            goto fail_shaders;
        }
    }

    vkDestroyShaderModule(dev, bgV, NULL);
    vkDestroyShaderModule(dev, bgF, NULL);
    vkDestroyShaderModule(dev, meshV, NULL);
    vkDestroyShaderModule(dev, meshF, NULL);
    vkDestroyShaderModule(dev, lineV, NULL);
    vkDestroyShaderModule(dev, lineF, NULL);
    vkDestroyShaderModule(dev, pickV, NULL);
    vkDestroyShaderModule(dev, pickF, NULL);
    return 0;

fail_shaders:
    if (bgV) vkDestroyShaderModule(dev, bgV, NULL);
    if (bgF) vkDestroyShaderModule(dev, bgF, NULL);
    if (meshV) vkDestroyShaderModule(dev, meshV, NULL);
    if (meshF) vkDestroyShaderModule(dev, meshF, NULL);
    if (lineV) vkDestroyShaderModule(dev, lineV, NULL);
    if (lineF) vkDestroyShaderModule(dev, lineF, NULL);
    if (pickV) vkDestroyShaderModule(dev, pickV, NULL);
    if (pickF) vkDestroyShaderModule(dev, pickF, NULL);
    return -1;
}

static void destroy_decal_image(VkEngine *eng) {
    if (!eng || !eng->device) return;
    if (eng->decalView) {
        vkDestroyImageView(eng->device, eng->decalView, NULL);
        eng->decalView = VK_NULL_HANDLE;
    }
    if (eng->decalImg) {
        vkDestroyImage(eng->device, eng->decalImg, NULL);
        eng->decalImg = VK_NULL_HANDLE;
    }
    if (eng->decalMem) {
        vkFreeMemory(eng->device, eng->decalMem, NULL);
        eng->decalMem = VK_NULL_HANDLE;
    }
    eng->decalImgWidth = 0;
    eng->decalImgHeight = 0;
}

static void update_mesh_descriptors(VkEngine *eng) {
    if (!eng || !eng->meshDescSet || !eng->uboDecals.buf || !eng->decalView || !eng->decalSampler) {
        return;
    }
    VkDescriptorBufferInfo bufInfo = {eng->uboDecals.buf, 0, sizeof(VkDecalUBO)};
    VkDescriptorImageInfo  imgInfo = {eng->decalSampler, eng->decalView, VK_IMAGE_LAYOUT_SHADER_READ_ONLY_OPTIMAL};

    VkWriteDescriptorSet writes[2] = {0};
    writes[0].sType = VK_STRUCTURE_TYPE_WRITE_DESCRIPTOR_SET;
    writes[0].dstSet = eng->meshDescSet;
    writes[0].dstBinding = 0;
    writes[0].descriptorCount = 1;
    writes[0].descriptorType = VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER;
    writes[0].pBufferInfo = &bufInfo;

    writes[1].sType = VK_STRUCTURE_TYPE_WRITE_DESCRIPTOR_SET;
    writes[1].dstSet = eng->meshDescSet;
    writes[1].dstBinding = 1;
    writes[1].descriptorCount = 1;
    writes[1].descriptorType = VK_DESCRIPTOR_TYPE_COMBINED_IMAGE_SAMPLER;
    writes[1].pImageInfo = &imgInfo;

    vkUpdateDescriptorSets(eng->device, 2, writes, 0, NULL);
}

static int upload_decal_image_data(VkEngine *eng, const uint8_t *rgba, int w, int h) {
    if (!eng || !rgba || w < 1 || h < 1) return -1;
    VkDevice dev = eng->device;

    if (eng->decalImg == VK_NULL_HANDLE || eng->decalImgWidth != w || eng->decalImgHeight != h) {
        vkDeviceWaitIdle(dev);
        destroy_decal_image(eng);

        VkImageCreateInfo ici = {0};
        ici.sType = VK_STRUCTURE_TYPE_IMAGE_CREATE_INFO;
        ici.imageType = VK_IMAGE_TYPE_2D;
        ici.format = VK_FORMAT_R8G8B8A8_UNORM;
        ici.extent.width = (uint32_t)w;
        ici.extent.height = (uint32_t)h;
        ici.extent.depth = 1;
        ici.mipLevels = 1;
        ici.arrayLayers = 1;
        ici.samples = VK_SAMPLE_COUNT_1_BIT;
        ici.tiling = VK_IMAGE_TILING_OPTIMAL;
        ici.usage = VK_IMAGE_USAGE_TRANSFER_DST_BIT | VK_IMAGE_USAGE_SAMPLED_BIT;
        ici.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
        ici.initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;
        if (vkCreateImage(dev, &ici, NULL, &eng->decalImg) != VK_SUCCESS) {
            return -1;
        }

        VkMemoryRequirements req;
        vkGetImageMemoryRequirements(dev, eng->decalImg, &req);
        uint32_t mt = find_mem_type(eng, req.memoryTypeBits, VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT);
        if (mt == UINT32_MAX) {
            mt = find_mem_type(eng, req.memoryTypeBits, 0);
        }
        if (mt == UINT32_MAX) {
            destroy_decal_image(eng);
            return -1;
        }
        VkMemoryAllocateInfo mai = {0};
        mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
        mai.allocationSize = req.size;
        mai.memoryTypeIndex = mt;
        if (vkAllocateMemory(dev, &mai, NULL, &eng->decalMem) != VK_SUCCESS) {
            destroy_decal_image(eng);
            return -1;
        }
        if (vkBindImageMemory(dev, eng->decalImg, eng->decalMem, 0) != VK_SUCCESS) {
            destroy_decal_image(eng);
            return -1;
        }

        VkImageViewCreateInfo ivci = {0};
        ivci.sType = VK_STRUCTURE_TYPE_IMAGE_VIEW_CREATE_INFO;
        ivci.image = eng->decalImg;
        ivci.viewType = VK_IMAGE_VIEW_TYPE_2D;
        ivci.format = VK_FORMAT_R8G8B8A8_UNORM;
        ivci.subresourceRange.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
        ivci.subresourceRange.baseMipLevel = 0;
        ivci.subresourceRange.levelCount = 1;
        ivci.subresourceRange.baseArrayLayer = 0;
        ivci.subresourceRange.layerCount = 1;
        if (vkCreateImageView(dev, &ivci, NULL, &eng->decalView) != VK_SUCCESS) {
            destroy_decal_image(eng);
            return -1;
        }
        eng->decalImgWidth = w;
        eng->decalImgHeight = h;
        update_mesh_descriptors(eng);
    }

    VkDeviceSize byteLen = (VkDeviceSize)w * (VkDeviceSize)h * 4;
    if (ensure_host_buffer(eng, &eng->decalStagingBuf, byteLen, VK_BUFFER_USAGE_TRANSFER_SRC_BIT) != 0) {
        return -1;
    }
    memcpy(eng->decalStagingBuf.mapped, rgba, (size_t)byteLen);

    vkResetFences(dev, 1, &eng->fence);
    vkResetCommandBuffer(eng->cmdBuf, 0);

    VkCommandBufferBeginInfo bi = {0};
    bi.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO;
    bi.flags = VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT;
    if (vkBeginCommandBuffer(eng->cmdBuf, &bi) != VK_SUCCESS) return -1;

    VkImageMemoryBarrier toTransfer = {0};
    toTransfer.sType = VK_STRUCTURE_TYPE_IMAGE_MEMORY_BARRIER;
    toTransfer.oldLayout = VK_IMAGE_LAYOUT_UNDEFINED;
    toTransfer.newLayout = VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL;
    toTransfer.srcQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED;
    toTransfer.dstQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED;
    toTransfer.image = eng->decalImg;
    toTransfer.subresourceRange.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    toTransfer.subresourceRange.levelCount = 1;
    toTransfer.subresourceRange.layerCount = 1;
    toTransfer.srcAccessMask = 0;
    toTransfer.dstAccessMask = VK_ACCESS_TRANSFER_WRITE_BIT;
    vkCmdPipelineBarrier(eng->cmdBuf,
        VK_PIPELINE_STAGE_TOP_OF_PIPE_BIT, VK_PIPELINE_STAGE_TRANSFER_BIT,
        0, 0, NULL, 0, NULL, 1, &toTransfer);

    VkBufferImageCopy region = {0};
    region.imageSubresource.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    region.imageSubresource.layerCount = 1;
    region.imageExtent.width = (uint32_t)w;
    region.imageExtent.height = (uint32_t)h;
    region.imageExtent.depth = 1;
    vkCmdCopyBufferToImage(eng->cmdBuf, eng->decalStagingBuf.buf, eng->decalImg,
        VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL, 1, &region);

    VkImageMemoryBarrier toShader = {0};
    toShader.sType = VK_STRUCTURE_TYPE_IMAGE_MEMORY_BARRIER;
    toShader.oldLayout = VK_IMAGE_LAYOUT_TRANSFER_DST_OPTIMAL;
    toShader.newLayout = VK_IMAGE_LAYOUT_SHADER_READ_ONLY_OPTIMAL;
    toShader.srcQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED;
    toShader.dstQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED;
    toShader.image = eng->decalImg;
    toShader.subresourceRange.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    toShader.subresourceRange.levelCount = 1;
    toShader.subresourceRange.layerCount = 1;
    toShader.srcAccessMask = VK_ACCESS_TRANSFER_WRITE_BIT;
    toShader.dstAccessMask = VK_ACCESS_SHADER_READ_BIT;
    vkCmdPipelineBarrier(eng->cmdBuf,
        VK_PIPELINE_STAGE_TRANSFER_BIT, VK_PIPELINE_STAGE_FRAGMENT_SHADER_BIT,
        0, 0, NULL, 0, NULL, 1, &toShader);

    if (vkEndCommandBuffer(eng->cmdBuf) != VK_SUCCESS) return -1;

    VkSubmitInfo si = {0};
    si.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO;
    si.commandBufferCount = 1;
    si.pCommandBuffers = &eng->cmdBuf;
    if (vkQueueSubmit(eng->queue, 1, &si, eng->fence) != VK_SUCCESS) return -1;
    if (vkWaitForFences(dev, 1, &eng->fence, VK_TRUE, UINT64_MAX) != VK_SUCCESS) return -1;
    return 0;
}

static int create_mesh_descriptors(VkEngine *eng) {
    VkDevice dev = eng->device;

    VkDescriptorSetLayoutBinding bindings[2] = {0};
    bindings[0].binding = 0;
    bindings[0].descriptorType = VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER;
    bindings[0].descriptorCount = 1;
    bindings[0].stageFlags = VK_SHADER_STAGE_FRAGMENT_BIT | VK_SHADER_STAGE_COMPUTE_BIT;

    bindings[1].binding = 1;
    bindings[1].descriptorType = VK_DESCRIPTOR_TYPE_COMBINED_IMAGE_SAMPLER;
    bindings[1].descriptorCount = 1;
    bindings[1].stageFlags = VK_SHADER_STAGE_FRAGMENT_BIT | VK_SHADER_STAGE_COMPUTE_BIT;

    VkDescriptorSetLayoutCreateInfo dslci = {0};
    dslci.sType = VK_STRUCTURE_TYPE_DESCRIPTOR_SET_LAYOUT_CREATE_INFO;
    dslci.bindingCount = 2;
    dslci.pBindings = bindings;
    if (vkCreateDescriptorSetLayout(dev, &dslci, NULL, &eng->meshDescLayout) != VK_SUCCESS) {
        return -1;
    }

    VkDescriptorPoolSize poolSizes[2] = {
        {VK_DESCRIPTOR_TYPE_UNIFORM_BUFFER, 1},
        {VK_DESCRIPTOR_TYPE_COMBINED_IMAGE_SAMPLER, 1},
    };
    VkDescriptorPoolCreateInfo dpci = {0};
    dpci.sType = VK_STRUCTURE_TYPE_DESCRIPTOR_POOL_CREATE_INFO;
    dpci.maxSets = 1;
    dpci.poolSizeCount = 2;
    dpci.pPoolSizes = poolSizes;
    if (vkCreateDescriptorPool(dev, &dpci, NULL, &eng->meshDescPool) != VK_SUCCESS) {
        return -1;
    }

    VkDescriptorSetAllocateInfo dsai = {0};
    dsai.sType = VK_STRUCTURE_TYPE_DESCRIPTOR_SET_ALLOCATE_INFO;
    dsai.descriptorPool = eng->meshDescPool;
    dsai.descriptorSetCount = 1;
    dsai.pSetLayouts = &eng->meshDescLayout;
    if (vkAllocateDescriptorSets(dev, &dsai, &eng->meshDescSet) != VK_SUCCESS) {
        return -1;
    }

    VkSamplerCreateInfo sci = {0};
    sci.sType = VK_STRUCTURE_TYPE_SAMPLER_CREATE_INFO;
    sci.magFilter = VK_FILTER_LINEAR;
    sci.minFilter = VK_FILTER_LINEAR;
    sci.mipmapMode = VK_SAMPLER_MIPMAP_MODE_LINEAR;
    sci.addressModeU = VK_SAMPLER_ADDRESS_MODE_CLAMP_TO_EDGE;
    sci.addressModeV = VK_SAMPLER_ADDRESS_MODE_CLAMP_TO_EDGE;
    sci.addressModeW = VK_SAMPLER_ADDRESS_MODE_CLAMP_TO_EDGE;
    sci.maxLod = 1.0f;
    if (vkCreateSampler(dev, &sci, NULL, &eng->decalSampler) != VK_SUCCESS) {
        return -1;
    }

    if (ensure_host_buffer(eng, &eng->uboDecals, sizeof(VkDecalUBO), VK_BUFFER_USAGE_UNIFORM_BUFFER_BIT) != 0) {
        return -1;
    }
    memset(eng->uboDecals.mapped, 0, sizeof(VkDecalUBO));

    // Seed with a 1x1 transparent pixel so descriptor set 0 is always valid with zero overhead.
    static const uint8_t emptyPx[4] = {0, 0, 0, 0};
    if (upload_decal_image_data(eng, emptyPx, 1, 1) != 0) {
        return -1;
    }
    return 0;
}

VkEngine* vk_engine_create(const VkShaderBlobs *shaders, char *errBuf, size_t errBufLen) {
    if (!shaders) {
        set_err(errBuf, errBufLen, "null shader blobs");
        return NULL;
    }

    VkEngine *eng = (VkEngine *)calloc(1, sizeof(VkEngine));
    if (!eng) {
        set_err(errBuf, errBufLen, "out of memory");
        return NULL;
    }

    VkApplicationInfo appInfo = {0};
    appInfo.sType = VK_STRUCTURE_TYPE_APPLICATION_INFO;
    appInfo.pApplicationName = "Aperture";
    appInfo.applicationVersion = VK_MAKE_VERSION(1, 0, 0);
    appInfo.pEngineName = "Aperture-gpuvk";
    appInfo.engineVersion = VK_MAKE_VERSION(1, 0, 0);
    appInfo.apiVersion = VK_API_VERSION_1_2;

    VkInstanceCreateInfo ici = {0};
    ici.sType = VK_STRUCTURE_TYPE_INSTANCE_CREATE_INFO;
    ici.pApplicationInfo = &appInfo;

    if (vkCreateInstance(&ici, NULL, &eng->instance) != VK_SUCCESS) {
        set_err(errBuf, errBufLen, "vkCreateInstance failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    uint32_t devCount = 0;
    if (vkEnumeratePhysicalDevices(eng->instance, &devCount, NULL) != VK_SUCCESS || devCount == 0) {
        set_err(errBuf, errBufLen, "no Vulkan physical devices found");
        vk_engine_destroy(eng);
        return NULL;
    }
    VkPhysicalDevice *devs = (VkPhysicalDevice *)calloc(devCount, sizeof(VkPhysicalDevice));
    if (!devs) {
        set_err(errBuf, errBufLen, "out of memory enumerating physical devices");
        vk_engine_destroy(eng);
        return NULL;
    }
    vkEnumeratePhysicalDevices(eng->instance, &devCount, devs);

    int bestScore = -1;
    VkPhysicalDevice bestDev = VK_NULL_HANDLE;
    uint32_t bestQF = 0;
    VkPhysicalDeviceProperties bestProps = {0};
    VkPhysicalDeviceFeatures bestFeats = {0};

    int bestHasCompute = 0;

    for (uint32_t i = 0; i < devCount; i++) {
        uint32_t qfCount = 0;
        vkGetPhysicalDeviceQueueFamilyProperties(devs[i], &qfCount, NULL);
        if (qfCount == 0) continue;
        VkQueueFamilyProperties *qfs = (VkQueueFamilyProperties *)calloc(qfCount, sizeof(VkQueueFamilyProperties));
        if (!qfs) continue;
        vkGetPhysicalDeviceQueueFamilyProperties(devs[i], &qfCount, qfs);

        int gfxIdx = -1;
        int hasCompute = 0;
        for (uint32_t q = 0; q < qfCount; q++) {
            if ((qfs[q].queueFlags & (VK_QUEUE_GRAPHICS_BIT | VK_QUEUE_COMPUTE_BIT)) ==
                (VK_QUEUE_GRAPHICS_BIT | VK_QUEUE_COMPUTE_BIT)) {
                gfxIdx = (int)q;
                hasCompute = 1;
                break;
            }
        }
        if (gfxIdx < 0) {
            for (uint32_t q = 0; q < qfCount; q++) {
                if (qfs[q].queueFlags & VK_QUEUE_GRAPHICS_BIT) {
                    gfxIdx = (int)q;
                    break;
                }
            }
        }
        free(qfs);
        if (gfxIdx < 0) continue;

        VkPhysicalDeviceProperties props;
        VkPhysicalDeviceFeatures feats;
        vkGetPhysicalDeviceProperties(devs[i], &props);
        vkGetPhysicalDeviceFeatures(devs[i], &feats);

        int score = 10;
        if (props.deviceType == VK_PHYSICAL_DEVICE_TYPE_DISCRETE_GPU) {
            score = 1000;
        } else if (props.deviceType == VK_PHYSICAL_DEVICE_TYPE_INTEGRATED_GPU) {
            score = 500;
        } else if (props.deviceType == VK_PHYSICAL_DEVICE_TYPE_VIRTUAL_GPU) {
            score = 200;
        } else if (props.deviceType == VK_PHYSICAL_DEVICE_TYPE_CPU) {
            score = 10;
        }
        VkSampleCountFlags counts = props.limits.framebufferColorSampleCounts & props.limits.framebufferDepthSampleCounts;
        if (counts & VK_SAMPLE_COUNT_4_BIT) {
            score += 50;
        }

        if (score > bestScore) {
            bestScore = score;
            bestDev = devs[i];
            bestQF = (uint32_t)gfxIdx;
            bestProps = props;
            bestFeats = feats;
            bestHasCompute = hasCompute;
        }
    }
    free(devs);

    if (bestDev == VK_NULL_HANDLE) {
        set_err(errBuf, errBufLen, "no Vulkan device with graphics queue");
        vk_engine_destroy(eng);
        return NULL;
    }

    eng->physDev = bestDev;
    eng->queueFamily = bestQF;
    eng->hasCompute = bestHasCompute;
    vkGetPhysicalDeviceMemoryProperties(bestDev, &eng->memProps);

    VkSampleCountFlags counts = bestProps.limits.framebufferColorSampleCounts & bestProps.limits.framebufferDepthSampleCounts;
    eng->msaaSamples = (counts & VK_SAMPLE_COUNT_4_BIT) ? VK_SAMPLE_COUNT_4_BIT : VK_SAMPLE_COUNT_1_BIT;
    eng->hasWireMode = bestFeats.fillModeNonSolid ? 1 : 0;

    snprintf(eng->deviceName, sizeof(eng->deviceName), "%s", bestProps.deviceName);
    snprintf(eng->driverInfo, sizeof(eng->driverInfo), "Vulkan %u.%u.%u (driver 0x%x, %dx MSAA)",
        VK_API_VERSION_MAJOR(bestProps.apiVersion),
        VK_API_VERSION_MINOR(bestProps.apiVersion),
        VK_API_VERSION_PATCH(bestProps.apiVersion),
        bestProps.driverVersion,
        (int)eng->msaaSamples);

    float qPrio = 1.0f;
    VkDeviceQueueCreateInfo qci = {0};
    qci.sType = VK_STRUCTURE_TYPE_DEVICE_QUEUE_CREATE_INFO;
    qci.queueFamilyIndex = eng->queueFamily;
    qci.queueCount = 1;
    qci.pQueuePriorities = &qPrio;

    VkPhysicalDeviceFeatures enabledFeats = {0};
    if (eng->hasWireMode) {
        enabledFeats.fillModeNonSolid = VK_TRUE;
    }

    VkDeviceCreateInfo dci = {0};
    dci.sType = VK_STRUCTURE_TYPE_DEVICE_CREATE_INFO;
    dci.queueCreateInfoCount = 1;
    dci.pQueueCreateInfos = &qci;
    dci.pEnabledFeatures = &enabledFeats;

    if (vkCreateDevice(eng->physDev, &dci, NULL, &eng->device) != VK_SUCCESS) {
        set_err(errBuf, errBufLen, "vkCreateDevice failed");
        vk_engine_destroy(eng);
        return NULL;
    }
    vkGetDeviceQueue(eng->device, eng->queueFamily, 0, &eng->queue);

    VkCommandPoolCreateInfo cpci = {0};
    cpci.sType = VK_STRUCTURE_TYPE_COMMAND_POOL_CREATE_INFO;
    cpci.flags = VK_COMMAND_POOL_CREATE_RESET_COMMAND_BUFFER_BIT;
    cpci.queueFamilyIndex = eng->queueFamily;
    if (vkCreateCommandPool(eng->device, &cpci, NULL, &eng->cmdPool) != VK_SUCCESS) {
        set_err(errBuf, errBufLen, "vkCreateCommandPool failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    VkCommandBufferAllocateInfo cbai = {0};
    cbai.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_ALLOCATE_INFO;
    cbai.commandPool = eng->cmdPool;
    cbai.level = VK_COMMAND_BUFFER_LEVEL_PRIMARY;
    cbai.commandBufferCount = 1;
    if (vkAllocateCommandBuffers(eng->device, &cbai, &eng->cmdBuf) != VK_SUCCESS) {
        set_err(errBuf, errBufLen, "vkAllocateCommandBuffers failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    VkFenceCreateInfo fci = {0};
    fci.sType = VK_STRUCTURE_TYPE_FENCE_CREATE_INFO;
    if (vkCreateFence(eng->device, &fci, NULL, &eng->fence) != VK_SUCCESS) {
        set_err(errBuf, errBufLen, "vkCreateFence failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    if (create_render_passes(eng) != 0) {
        set_err(errBuf, errBufLen, "create_render_passes failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    if (create_mesh_descriptors(eng) != 0) {
        set_err(errBuf, errBufLen, "create_mesh_descriptors failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    if (create_pipelines(eng, shaders) != 0) {
        set_err(errBuf, errBufLen, "create_pipelines failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    if (create_pt_pipeline(eng, shaders) != 0) {
        set_err(errBuf, errBufLen, "create_pt_pipeline failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    return eng;
}

void vk_engine_destroy(VkEngine *eng) {
    if (!eng) return;
    if (eng->device) {
        vkDeviceWaitIdle(eng->device);
        destroy_targets(eng);
        destroy_pt_targets(eng);
        destroy_decal_image(eng);
        destroy_buffer(eng->device, &eng->uboDecals);
        destroy_buffer(eng->device, &eng->decalStagingBuf);
        if (eng->decalSampler)   vkDestroySampler(eng->device, eng->decalSampler, NULL);
        if (eng->meshDescPool)   vkDestroyDescriptorPool(eng->device, eng->meshDescPool, NULL);
        if (eng->meshDescLayout) vkDestroyDescriptorSetLayout(eng->device, eng->meshDescLayout, NULL);
        destroy_buffer(eng->device, &eng->ssboBVHNodes);
        destroy_buffer(eng->device, &eng->ssboPTTris);
        destroy_buffer(eng->device, &eng->uboPTParams);
        destroy_buffer(eng->device, &eng->readbackBuf);
        destroy_buffer(eng->device, &eng->pickReadbackBuf);
        destroy_buffer(eng->device, &eng->vbOpaque);
        destroy_buffer(eng->device, &eng->vbWire);
        destroy_buffer(eng->device, &eng->vbTranslucent);
        destroy_buffer(eng->device, &eng->vbGridLines);
        destroy_buffer(eng->device, &eng->vbOverlayLines);
        destroy_buffer(eng->device, &eng->vbGizmo);
        destroy_buffer(eng->device, &eng->vbGizmoPick);

        if (eng->pipePT)       vkDestroyPipeline(eng->device, eng->pipePT, NULL);
        if (eng->ptPipeLayout) vkDestroyPipelineLayout(eng->device, eng->ptPipeLayout, NULL);
        if (eng->ptDescPool)   vkDestroyDescriptorPool(eng->device, eng->ptDescPool, NULL);
        if (eng->ptDescLayout) vkDestroyDescriptorSetLayout(eng->device, eng->ptDescLayout, NULL);

        if (eng->pipeBg)              vkDestroyPipeline(eng->device, eng->pipeBg, NULL);
        if (eng->pipeMeshOpaque)      vkDestroyPipeline(eng->device, eng->pipeMeshOpaque, NULL);
        if (eng->pipeMeshWire)             vkDestroyPipeline(eng->device, eng->pipeMeshWire, NULL);
        if (eng->pipeMeshTranslucentBack)  vkDestroyPipeline(eng->device, eng->pipeMeshTranslucentBack, NULL);
        if (eng->pipeMeshTranslucentFront) vkDestroyPipeline(eng->device, eng->pipeMeshTranslucentFront, NULL);
        if (eng->pipeLine)            vkDestroyPipeline(eng->device, eng->pipeLine, NULL);
        if (eng->pipeLineNoDepth)     vkDestroyPipeline(eng->device, eng->pipeLineNoDepth, NULL);
        if (eng->pipePick)            vkDestroyPipeline(eng->device, eng->pipePick, NULL);

        if (eng->bgLayout)   vkDestroyPipelineLayout(eng->device, eng->bgLayout, NULL);
        if (eng->meshLayout) vkDestroyPipelineLayout(eng->device, eng->meshLayout, NULL);
        if (eng->lineLayout) vkDestroyPipelineLayout(eng->device, eng->lineLayout, NULL);

        if (eng->mainRenderPass) vkDestroyRenderPass(eng->device, eng->mainRenderPass, NULL);
        if (eng->pickRenderPass) vkDestroyRenderPass(eng->device, eng->pickRenderPass, NULL);

        if (eng->fence)   vkDestroyFence(eng->device, eng->fence, NULL);
        if (eng->cmdPool) vkDestroyCommandPool(eng->device, eng->cmdPool, NULL);

        vkDestroyDevice(eng->device, NULL);
    }
    if (eng->instance) {
        vkDestroyInstance(eng->instance, NULL);
    }
    free(eng);
}

const char* vk_engine_device_name(const VkEngine *eng) {
    return eng ? eng->deviceName : "";
}

const char* vk_engine_driver_info(const VkEngine *eng) {
    return eng ? eng->driverInfo : "";
}

int vk_engine_sample_count(const VkEngine *eng) {
    return eng ? (int)eng->msaaSamples : 1;
}

static int upload_vbo(VkEngine *eng, GpuBuffer *b, const void *data, size_t count, size_t elemSize) {
    if (!data || count == 0) {
        b->count = 0;
        return 0;
    }
    VkDeviceSize bytes = (VkDeviceSize)count * (VkDeviceSize)elemSize;
    if (ensure_host_buffer(eng, b, bytes, VK_BUFFER_USAGE_VERTEX_BUFFER_BIT) != 0) {
        return -1;
    }
    memcpy(b->mapped, data, (size_t)bytes);
    b->count = (uint32_t)count;
    return 0;
}

int vk_engine_upload_scene(
    VkEngine *eng,
    const VkMeshVertex *opaqueVerts, size_t opaqueCount,
    const VkMeshVertex *wireVerts, size_t wireCount,
    const VkMeshVertex *translucentVerts, size_t translucentCount,
    const VkLineVertex *gridLines, size_t gridCount,
    const VkLineVertex *overlayLines, size_t overlayCount
) {
    if (!eng) return -1;
    if (upload_vbo(eng, &eng->vbOpaque, opaqueVerts, opaqueCount, sizeof(VkMeshVertex)) != 0) return -1;
    if (upload_vbo(eng, &eng->vbWire, wireVerts, wireCount, sizeof(VkMeshVertex)) != 0) return -1;
    if (upload_vbo(eng, &eng->vbTranslucent, translucentVerts, translucentCount, sizeof(VkMeshVertex)) != 0) return -1;
    if (upload_vbo(eng, &eng->vbGridLines, gridLines, gridCount, sizeof(VkLineVertex)) != 0) return -1;
    if (upload_vbo(eng, &eng->vbOverlayLines, overlayLines, overlayCount, sizeof(VkLineVertex)) != 0) return -1;
    return 0;
}

int vk_engine_upload_gizmo(
    VkEngine *eng,
    const VkMeshVertex *gizmoVerts, size_t gizmoCount,
    const VkMeshVertex *gizmoPickVerts, size_t gizmoPickCount
) {
    if (!eng) return -1;
    if (upload_vbo(eng, &eng->vbGizmo, gizmoVerts, gizmoCount, sizeof(VkMeshVertex)) != 0) return -1;
    if (upload_vbo(eng, &eng->vbGizmoPick, gizmoPickVerts, gizmoPickCount, sizeof(VkMeshVertex)) != 0) return -1;
    return 0;
}

int vk_engine_upload_decals(
    VkEngine *eng,
    const VkDecalUBO *ubo,
    const uint8_t *atlasRGBA,
    int atlasWidth,
    int atlasHeight
) {
    if (!eng || !eng->uboDecals.mapped) return -1;
    if (ubo) {
        memcpy(eng->uboDecals.mapped, ubo, sizeof(VkDecalUBO));
    } else {
        memset(eng->uboDecals.mapped, 0, sizeof(VkDecalUBO));
    }
    if (!atlasRGBA || atlasWidth < 1 || atlasHeight < 1) {
        if (eng->decalImgWidth != 1 || eng->decalImgHeight != 1) {
            static const uint8_t emptyPx[4] = {0, 0, 0, 0};
            if (upload_decal_image_data(eng, emptyPx, 1, 1) != 0) return -1;
        }
        return 0;
    }
    return upload_decal_image_data(eng, atlasRGBA, atlasWidth, atlasHeight);
}

int vk_engine_render(VkEngine *eng, const VkFrameParams *p, uint8_t *dstRGBA) {
    if (!eng || !p || !dstRGBA) return -1;
    if (ensure_targets(eng, p->width, p->height) != 0) return -1;

    vkResetFences(eng->device, 1, &eng->fence);
    vkResetCommandBuffer(eng->cmdBuf, 0);

    VkCommandBufferBeginInfo bi = {0};
    bi.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO;
    bi.flags = VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT;
    if (vkBeginCommandBuffer(eng->cmdBuf, &bi) != VK_SUCCESS) return -1;

    VkClearValue clears[3] = {0};
    clears[1].depthStencil.depth = 1.0f;
    clears[1].depthStencil.stencil = 0;

    VkRenderPassBeginInfo rpbi = {0};
    rpbi.sType = VK_STRUCTURE_TYPE_RENDER_PASS_BEGIN_INFO;
    rpbi.renderPass = eng->mainRenderPass;
    rpbi.framebuffer = eng->mainFB;
    rpbi.renderArea.extent.width = (uint32_t)eng->width;
    rpbi.renderArea.extent.height = (uint32_t)eng->height;
    rpbi.clearValueCount = (eng->msaaSamples > VK_SAMPLE_COUNT_1_BIT) ? 3 : 2;
    rpbi.pClearValues = clears;

    vkCmdBeginRenderPass(eng->cmdBuf, &rpbi, VK_SUBPASS_CONTENTS_INLINE);

    VkViewport vp = {0.0f, 0.0f, (float)eng->width, (float)eng->height, 0.0f, 1.0f};
    VkRect2D   sc = {{0, 0}, {(uint32_t)eng->width, (uint32_t)eng->height}};
    vkCmdSetViewport(eng->cmdBuf, 0, 1, &vp);
    vkCmdSetScissor(eng->cmdBuf, 0, 1, &sc);

    // 1. Studio horizon / atmospheric sky background
    {
        BgPushConst bgPC;
        memcpy(bgPC.topColor, p->bgTop, sizeof(bgPC.topColor));
        memcpy(bgPC.midColor, p->bgMid, sizeof(bgPC.midColor));
        memcpy(bgPC.botColor, p->bgBot, sizeof(bgPC.botColor));
        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeBg);
        vkCmdPushConstants(eng->cmdBuf, eng->bgLayout, VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(bgPC), &bgPC);
        vkCmdDraw(eng->cmdBuf, 3, 1, 0, 0);
    }

    MeshPushConst mpc = {0};
    memcpy(mpc.mvp, p->mvp, sizeof(mpc.mvp));
    memcpy(mpc.eyePos, p->eyePos, sizeof(mpc.eyePos));
    memcpy(mpc.slicePlane, p->slicePlane, sizeof(mpc.slicePlane));
    memcpy(mpc.overrideColor, p->wireColor, sizeof(mpc.overrideColor));
    mpc.flags[0] = p->sliceEnabled;
    mpc.flags[1] = p->colormapID;
    mpc.flags[2] = p->meshModeOverride;
    mpc.flags[3] = p->darkTheme;

    VkDeviceSize zeroOff = 0;

    // 2. Opaque meshes
    if (eng->vbOpaque.count > 0) {
        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshOpaque);
        vkCmdBindDescriptorSets(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->meshLayout, 0, 1, &eng->meshDescSet, 0, NULL);
        vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(mpc), &mpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbOpaque.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbOpaque.count, 1, 0, 0);
    }

    // 3. Wireframe HLR overlay
    if (p->hasWire && eng->hasWireMode && eng->pipeMeshWire && eng->vbWire.count > 0) {
        MeshPushConst wpc = mpc;
        wpc.flags[1] = 0;
        wpc.flags[2] = 1;
        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshWire);
        vkCmdBindDescriptorSets(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->meshLayout, 0, 1, &eng->meshDescSet, 0, NULL);
        vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(wpc), &wpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbWire.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbWire.count, 1, 0, 0);
    }

    // 4. Studio floor grid + datum axes (depth-tested against opaque aircraft)
    if (eng->vbGridLines.count > 0) {
        LinePushConst lpc = {0};
        memcpy(lpc.mvp, p->mvp, sizeof(lpc.mvp));
        memcpy(lpc.gridCenter, p->gridCenter, sizeof(lpc.gridCenter));
        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeLine);
        vkCmdPushConstants(eng->cmdBuf, eng->lineLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(lpc), &lpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbGridLines.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbGridLines.count, 1, 0, 0);
    }

    // 5. Translucent meshes: two-pass back-then-front culling (zero canopy zebra artifacts)
    if (eng->vbTranslucent.count > 0) {
        MeshPushConst tpc = mpc;
        tpc.flags[1] = 0;
        tpc.flags[2] = 0;
        vkCmdBindDescriptorSets(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->meshLayout, 0, 1, &eng->meshDescSet, 0, NULL);
        vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(tpc), &tpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbTranslucent.buf, &zeroOff);

        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshTranslucentBack);
        vkCmdDraw(eng->cmdBuf, eng->vbTranslucent.count, 1, 0, 0);

        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshTranslucentFront);
        vkCmdDraw(eng->cmdBuf, eng->vbTranslucent.count, 1, 0, 0);
    }

    // 6. Overlay lines (Mach cone wireframe, streamlines, active cross-section loop)
    if (eng->vbOverlayLines.count > 0) {
        LinePushConst lpc = {0};
        memcpy(lpc.mvp, p->mvp, sizeof(lpc.mvp));
        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeLine);
        vkCmdPushConstants(eng->cmdBuf, eng->lineLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(lpc), &lpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbOverlayLines.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbOverlayLines.count, 1, 0, 0);
    }

    // 7. Always-on-top 3D RGB XYZ Gizmo (clear depth within render pass, then draw)
    if (eng->vbGizmo.count > 0) {
        VkClearAttachment ca = {0};
        ca.aspectMask = VK_IMAGE_ASPECT_DEPTH_BIT;
        ca.clearValue.depthStencil.depth = 1.0f;
        VkClearRect cr = {{{0, 0}, {(uint32_t)eng->width, (uint32_t)eng->height}}, 0, 1};
        vkCmdClearAttachments(eng->cmdBuf, 1, &ca, 1, &cr);

        MeshPushConst gpc = mpc;
        gpc.flags[0] = 0; // never clip gizmo
        gpc.flags[1] = 0;
        gpc.flags[2] = 0;
        vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshOpaque);
        vkCmdBindDescriptorSets(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->meshLayout, 0, 1, &eng->meshDescSet, 0, NULL);
        vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(gpc), &gpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbGizmo.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbGizmo.count, 1, 0, 0);
    }

    vkCmdEndRenderPass(eng->cmdBuf);

    // Copy resolved RGBA8 image -> persistently-mapped host-coherent staging buffer
    VkBufferImageCopy region = {0};
    region.imageSubresource.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    region.imageSubresource.mipLevel = 0;
    region.imageSubresource.baseArrayLayer = 0;
    region.imageSubresource.layerCount = 1;
    region.imageExtent.width = (uint32_t)eng->width;
    region.imageExtent.height = (uint32_t)eng->height;
    region.imageExtent.depth = 1;
    vkCmdCopyImageToBuffer(eng->cmdBuf, eng->resolveImg, VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL,
        eng->readbackBuf.buf, 1, &region);

    if (vkEndCommandBuffer(eng->cmdBuf) != VK_SUCCESS) return -1;

    VkSubmitInfo si = {0};
    si.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO;
    si.commandBufferCount = 1;
    si.pCommandBuffers = &eng->cmdBuf;
    if (vkQueueSubmit(eng->queue, 1, &si, eng->fence) != VK_SUCCESS) return -1;
    if (vkWaitForFences(eng->device, 1, &eng->fence, VK_TRUE, UINT64_MAX) != VK_SUCCESS) return -1;

    memcpy(dstRGBA, eng->readbackBuf.mapped, (size_t)eng->width * (size_t)eng->height * 4);
    return 0;
}

int vk_engine_pick(VkEngine *eng, const VkFrameParams *p, int x, int y, uint32_t *outPickID) {
    if (!eng || !p || !outPickID) return -1;
    *outPickID = 0;
    if (x < 0 || y < 0 || x >= p->width || y >= p->height) return 0;
    if (ensure_targets(eng, p->width, p->height) != 0) return -1;

    vkResetFences(eng->device, 1, &eng->fence);
    vkResetCommandBuffer(eng->cmdBuf, 0);

    VkCommandBufferBeginInfo bi = {0};
    bi.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO;
    bi.flags = VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT;
    if (vkBeginCommandBuffer(eng->cmdBuf, &bi) != VK_SUCCESS) return -1;

    VkClearValue clears[2] = {0};
    clears[0].color.uint32[0] = 0;
    clears[1].depthStencil.depth = 1.0f;

    VkRenderPassBeginInfo rpbi = {0};
    rpbi.sType = VK_STRUCTURE_TYPE_RENDER_PASS_BEGIN_INFO;
    rpbi.renderPass = eng->pickRenderPass;
    rpbi.framebuffer = eng->pickFB;
    rpbi.renderArea.extent.width = (uint32_t)eng->width;
    rpbi.renderArea.extent.height = (uint32_t)eng->height;
    rpbi.clearValueCount = 2;
    rpbi.pClearValues = clears;

    vkCmdBeginRenderPass(eng->cmdBuf, &rpbi, VK_SUBPASS_CONTENTS_INLINE);

    VkViewport vp = {0.0f, 0.0f, (float)eng->width, (float)eng->height, 0.0f, 1.0f};
    VkRect2D   sc = {{0, 0}, {(uint32_t)eng->width, (uint32_t)eng->height}};
    vkCmdSetViewport(eng->cmdBuf, 0, 1, &vp);
    vkCmdSetScissor(eng->cmdBuf, 0, 1, &sc);

    MeshPushConst mpc = {0};
    memcpy(mpc.mvp, p->mvp, sizeof(mpc.mvp));
    memcpy(mpc.slicePlane, p->slicePlane, sizeof(mpc.slicePlane));
    mpc.flags[0] = p->sliceEnabled;

    VkDeviceSize zeroOff = 0;
    vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipePick);
    vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(mpc), &mpc);

    if (eng->vbOpaque.count > 0) {
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbOpaque.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbOpaque.count, 1, 0, 0);
    }
    if (!p->skipTranslucentPick && eng->vbTranslucent.count > 0) {
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbTranslucent.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbTranslucent.count, 1, 0, 0);
    }

    if (eng->vbGizmoPick.count > 0) {
        VkClearAttachment ca = {0};
        ca.aspectMask = VK_IMAGE_ASPECT_DEPTH_BIT;
        ca.clearValue.depthStencil.depth = 1.0f;
        VkClearRect cr = {{{0, 0}, {(uint32_t)eng->width, (uint32_t)eng->height}}, 0, 1};
        vkCmdClearAttachments(eng->cmdBuf, 1, &ca, 1, &cr);

        MeshPushConst gpc = mpc;
        gpc.flags[0] = 0;
        vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(gpc), &gpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbGizmoPick.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbGizmoPick.count, 1, 0, 0);
    }

    vkCmdEndRenderPass(eng->cmdBuf);

    VkBufferImageCopy region = {0};
    region.imageSubresource.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    region.imageSubresource.layerCount = 1;
    region.imageOffset.x = x;
    region.imageOffset.y = y;
    region.imageExtent.width = 1;
    region.imageExtent.height = 1;
    region.imageExtent.depth = 1;
    vkCmdCopyImageToBuffer(eng->cmdBuf, eng->pickImg, VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL,
        eng->pickReadbackBuf.buf, 1, &region);

    if (vkEndCommandBuffer(eng->cmdBuf) != VK_SUCCESS) return -1;

    VkSubmitInfo si = {0};
    si.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO;
    si.commandBufferCount = 1;
    si.pCommandBuffers = &eng->cmdBuf;
    if (vkQueueSubmit(eng->queue, 1, &si, eng->fence) != VK_SUCCESS) return -1;
    if (vkWaitForFences(eng->device, 1, &eng->fence, VK_TRUE, UINT64_MAX) != VK_SUCCESS) return -1;

    *outPickID = *(const uint32_t *)eng->pickReadbackBuf.mapped;
    return 0;
}

int vk_engine_pick_rect(VkEngine *eng, const VkFrameParams *p, int x0, int y0, int rw, int rh, uint32_t *outPickIDs) {
    if (!eng || !p || !outPickIDs) return -1;
    if (rw <= 0 || rh <= 0) return 0;
    if (x0 < 0 || y0 < 0 || x0 + rw > p->width || y0 + rh > p->height) return -1;
    if (ensure_targets(eng, p->width, p->height) != 0) return -1;

    vkResetFences(eng->device, 1, &eng->fence);
    vkResetCommandBuffer(eng->cmdBuf, 0);

    VkCommandBufferBeginInfo bi = {0};
    bi.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO;
    bi.flags = VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT;
    if (vkBeginCommandBuffer(eng->cmdBuf, &bi) != VK_SUCCESS) return -1;

    VkClearValue clears[2] = {0};
    clears[0].color.uint32[0] = 0;
    clears[1].depthStencil.depth = 1.0f;

    VkRenderPassBeginInfo rpbi = {0};
    rpbi.sType = VK_STRUCTURE_TYPE_RENDER_PASS_BEGIN_INFO;
    rpbi.renderPass = eng->pickRenderPass;
    rpbi.framebuffer = eng->pickFB;
    rpbi.renderArea.extent.width = (uint32_t)eng->width;
    rpbi.renderArea.extent.height = (uint32_t)eng->height;
    rpbi.clearValueCount = 2;
    rpbi.pClearValues = clears;

    vkCmdBeginRenderPass(eng->cmdBuf, &rpbi, VK_SUBPASS_CONTENTS_INLINE);

    VkViewport vp = {0.0f, 0.0f, (float)eng->width, (float)eng->height, 0.0f, 1.0f};
    VkRect2D   sc = {{0, 0}, {(uint32_t)eng->width, (uint32_t)eng->height}};
    vkCmdSetViewport(eng->cmdBuf, 0, 1, &vp);
    vkCmdSetScissor(eng->cmdBuf, 0, 1, &sc);

    MeshPushConst mpc = {0};
    memcpy(mpc.mvp, p->mvp, sizeof(mpc.mvp));
    memcpy(mpc.slicePlane, p->slicePlane, sizeof(mpc.slicePlane));
    mpc.flags[0] = p->sliceEnabled;

    VkDeviceSize zeroOff = 0;
    vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipePick);
    vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(mpc), &mpc);

    if (eng->vbOpaque.count > 0) {
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbOpaque.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbOpaque.count, 1, 0, 0);
    }
    if (!p->skipTranslucentPick && eng->vbTranslucent.count > 0) {
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbTranslucent.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbTranslucent.count, 1, 0, 0);
    }

    if (eng->vbGizmoPick.count > 0) {
        VkClearAttachment ca = {0};
        ca.aspectMask = VK_IMAGE_ASPECT_DEPTH_BIT;
        ca.clearValue.depthStencil.depth = 1.0f;
        VkClearRect cr = {{{0, 0}, {(uint32_t)eng->width, (uint32_t)eng->height}}, 0, 1};
        vkCmdClearAttachments(eng->cmdBuf, 1, &ca, 1, &cr);

        MeshPushConst gpc = mpc;
        gpc.flags[0] = 0;
        vkCmdPushConstants(eng->cmdBuf, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(gpc), &gpc);
        vkCmdBindVertexBuffers(eng->cmdBuf, 0, 1, &eng->vbGizmoPick.buf, &zeroOff);
        vkCmdDraw(eng->cmdBuf, eng->vbGizmoPick.count, 1, 0, 0);
    }

    vkCmdEndRenderPass(eng->cmdBuf);

    VkBufferImageCopy region = {0};
    region.imageSubresource.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    region.imageSubresource.layerCount = 1;
    region.imageOffset.x = x0;
    region.imageOffset.y = y0;
    region.imageExtent.width = (uint32_t)rw;
    region.imageExtent.height = (uint32_t)rh;
    region.imageExtent.depth = 1;
    vkCmdCopyImageToBuffer(eng->cmdBuf, eng->pickImg, VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL,
        eng->readbackBuf.buf, 1, &region);

    if (vkEndCommandBuffer(eng->cmdBuf) != VK_SUCCESS) return -1;

    VkSubmitInfo si = {0};
    si.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO;
    si.commandBufferCount = 1;
    si.pCommandBuffers = &eng->cmdBuf;
    if (vkQueueSubmit(eng->queue, 1, &si, eng->fence) != VK_SUCCESS) return -1;
    if (vkWaitForFences(eng->device, 1, &eng->fence, VK_TRUE, UINT64_MAX) != VK_SUCCESS) return -1;

    memcpy(outPickIDs, eng->readbackBuf.mapped, (size_t)rw * (size_t)rh * sizeof(uint32_t));
    return 0;
}

int vk_engine_upload_bvh(
    VkEngine *eng,
    const VkBVHNode *nodes, size_t nodeCount,
    const VkPTTri *tris, size_t triCount
) {
    if (!eng || !eng->pipePT) return -1;
    vkDeviceWaitIdle(eng->device);

    VkDeviceSize nodeBytes = (VkDeviceSize)nodeCount * sizeof(VkBVHNode);
    VkDeviceSize triBytes  = (VkDeviceSize)triCount * sizeof(VkPTTri);

    if (ensure_ssbo_host_buffer(eng, &eng->ssboBVHNodes, nodeBytes) != 0) return -1;
    if (ensure_ssbo_host_buffer(eng, &eng->ssboPTTris, triBytes) != 0) return -1;

    if (nodes && nodeBytes > 0) {
        memcpy(eng->ssboBVHNodes.mapped, nodes, (size_t)nodeBytes);
    }
    if (tris && triBytes > 0) {
        memcpy(eng->ssboPTTris.mapped, tris, (size_t)triBytes);
    }
    eng->ssboBVHNodes.count = (uint32_t)nodeCount;
    eng->ssboPTTris.count   = (uint32_t)triCount;

    // Always mark compute descriptors dirty after BVH upload: Vulkan drivers (e.g. RADV)
    // frequently reuse the numeric VkBuffer handle after vkDestroyBuffer + vkCreateBuffer,
    // so comparing handle values misses reallocated GPUVM mappings and causes page faults.
    eng->ptDescDirty = 1;
    return 0;
}

int vk_engine_pathtrace(VkEngine *eng, const VkPTParams *p, uint8_t *dstRGBA) {
    if (!eng || !eng->pipePT || !p || !dstRGBA || p->width <= 0 || p->height <= 0) return -1;
    if (ensure_pt_targets(eng, p->width, p->height) != 0) return -1;
    if (eng->ptDescDirty) {
        update_pt_descriptors(eng);
    }

    memcpy(eng->uboPTParams.mapped, p, sizeof(VkPTParams));

    vkResetFences(eng->device, 1, &eng->fence);
    vkResetCommandBuffer(eng->cmdBuf, 0);

    VkCommandBufferBeginInfo bi = {0};
    bi.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO;
    bi.flags = VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT;
    if (vkBeginCommandBuffer(eng->cmdBuf, &bi) != VK_SUCCESS) return -1;

    uint32_t gx = ((uint32_t)eng->ptWidth + 7u) / 8u;
    uint32_t gy = ((uint32_t)eng->ptHeight + 7u) / 8u;

    VkDescriptorSet ptSets[2] = {eng->ptDescSet, eng->meshDescSet};
    vkCmdBindPipeline(eng->cmdBuf, VK_PIPELINE_BIND_POINT_COMPUTE, eng->pipePT);
    vkCmdBindDescriptorSets(eng->cmdBuf, VK_PIPELINE_BIND_POINT_COMPUTE, eng->ptPipeLayout,
        0, 2, ptSets, 0, NULL);

    // Pass 0: Monte Carlo BVH Path Trace + Temporal Accumulation
    int32_t pass0 = 0;
    vkCmdPushConstants(eng->cmdBuf, eng->ptPipeLayout, VK_SHADER_STAGE_COMPUTE_BIT, 0, sizeof(int32_t), &pass0);
    vkCmdDispatch(eng->cmdBuf, gx, gy, 1);

    VkMemoryBarrier compBarrier = {0};
    compBarrier.sType = VK_STRUCTURE_TYPE_MEMORY_BARRIER;
    compBarrier.srcAccessMask = VK_ACCESS_SHADER_WRITE_BIT;
    compBarrier.dstAccessMask = VK_ACCESS_SHADER_READ_BIT;
    vkCmdPipelineBarrier(eng->cmdBuf,
        VK_PIPELINE_STAGE_COMPUTE_SHADER_BIT, VK_PIPELINE_STAGE_COMPUTE_SHADER_BIT,
        0, 1, &compBarrier, 0, NULL, 0, NULL);

    // Pass 1: Edge-Preserving À-Trous Denoise Step 1 (accum -> denoiseBuf)
    int32_t pass1 = 1;
    vkCmdPushConstants(eng->cmdBuf, eng->ptPipeLayout, VK_SHADER_STAGE_COMPUTE_BIT, 0, sizeof(int32_t), &pass1);
    vkCmdDispatch(eng->cmdBuf, gx, gy, 1);

    vkCmdPipelineBarrier(eng->cmdBuf,
        VK_PIPELINE_STAGE_COMPUTE_SHADER_BIT, VK_PIPELINE_STAGE_COMPUTE_SHADER_BIT,
        0, 1, &compBarrier, 0, NULL, 0, NULL);

    // Pass 2: Edge-Preserving À-Trous Denoise Step 2 + AgX Filmic Tone Mapping (denoiseBuf -> outPixels)
    int32_t pass2 = 2;
    vkCmdPushConstants(eng->cmdBuf, eng->ptPipeLayout, VK_SHADER_STAGE_COMPUTE_BIT, 0, sizeof(int32_t), &pass2);
    vkCmdDispatch(eng->cmdBuf, gx, gy, 1);

    VkMemoryBarrier xferBarrier = {0};
    xferBarrier.sType = VK_STRUCTURE_TYPE_MEMORY_BARRIER;
    xferBarrier.srcAccessMask = VK_ACCESS_SHADER_WRITE_BIT;
    xferBarrier.dstAccessMask = VK_ACCESS_TRANSFER_READ_BIT;
    vkCmdPipelineBarrier(eng->cmdBuf,
        VK_PIPELINE_STAGE_COMPUTE_SHADER_BIT, VK_PIPELINE_STAGE_TRANSFER_BIT,
        0, 1, &xferBarrier, 0, NULL, 0, NULL);

    VkBufferCopy copyReg = {0};
    copyReg.size = (VkDeviceSize)eng->ptWidth * (VkDeviceSize)eng->ptHeight * 4;
    vkCmdCopyBuffer(eng->cmdBuf, eng->ssboPTOut.buf, eng->readbackBuf.buf, 1, &copyReg);

    if (vkEndCommandBuffer(eng->cmdBuf) != VK_SUCCESS) return -1;

    VkSubmitInfo si = {0};
    si.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO;
    si.commandBufferCount = 1;
    si.pCommandBuffers = &eng->cmdBuf;
    if (vkQueueSubmit(eng->queue, 1, &si, eng->fence) != VK_SUCCESS) return -1;
    if (vkWaitForFences(eng->device, 1, &eng->fence, VK_TRUE, UINT64_MAX) != VK_SUCCESS) return -1;

    memcpy(dstRGBA, eng->readbackBuf.mapped, (size_t)eng->ptWidth * (size_t)eng->ptHeight * 4);
    return 0;
}
