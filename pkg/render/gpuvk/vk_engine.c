//go:build linux && cgo

#include "vk_engine_internal.h"
#include <unistd.h>

static void set_err(char *buf, size_t len, const char *msg) {
    if (buf && len > 0) {
        snprintf(buf, len, "%s", msg);
    }
}

uint32_t vk_eng_find_mem_type(const VkEngine *eng, uint32_t typeBits, VkMemoryPropertyFlags props) {
    for (uint32_t i = 0; i < eng->memProps.memoryTypeCount; i++) {
        if ((typeBits & (1u << i)) && (eng->memProps.memoryTypes[i].propertyFlags & props) == props) {
            return i;
        }
    }
    return UINT32_MAX;
}

int vk_eng_alloc_mem(VkEngine *eng, VkDeviceSize reqSize, uint32_t memTypeIndex, VkDeviceMemory *outMem, VkDeviceSize *outSize, int *outDevLocal) {
    VkMemoryAllocateInfo mai = {0};
    mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
    mai.allocationSize = reqSize;
    mai.memoryTypeIndex = memTypeIndex;
    if (vkAllocateMemory(eng->device, &mai, NULL, outMem) != VK_SUCCESS) {
        *outMem = VK_NULL_HANDLE;
        if (outSize) *outSize = 0;
        if (outDevLocal) *outDevLocal = 0;
        return -1;
    }
    eng->activeAllocations++;
    if (outSize) *outSize = reqSize;
    if (outDevLocal) {
        VkMemoryPropertyFlags flags = eng->memProps.memoryTypes[memTypeIndex].propertyFlags;
        *outDevLocal = (flags & VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT) ? 1 : 0;
    }
    return 0;
}

void vk_eng_free_mem(VkEngine *eng, VkDeviceMemory *mem, VkDeviceSize *size, int *devLocal) {
    if (mem && *mem != VK_NULL_HANDLE) {
        vkFreeMemory(eng->device, *mem, NULL);
        *mem = VK_NULL_HANDLE;
        if (eng->activeAllocations > 0) {
            eng->activeAllocations--;
        }
    }
    if (size) *size = 0;
    if (devLocal) *devLocal = 0;
}

void vk_eng_destroy_buffer(VkEngine *eng, GpuBuffer *b) {
    VkDevice dev = eng->device;
    if (b->mapped) {
        vkUnmapMemory(dev, b->mem);
        b->mapped = NULL;
    }
    if (b->buf) {
        vkDestroyBuffer(dev, b->buf, NULL);
        b->buf = VK_NULL_HANDLE;
    }
    vk_eng_free_mem(eng, &b->mem, &b->allocSize, &b->isDeviceLocal);
    b->capacity = 0;
    b->count = 0;
}

int vk_eng_ensure_host_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes, VkBufferUsageFlags usage) {
    if (bytes == 0) {
        b->count = 0;
        return 0;
    }
    if (b->buf && b->capacity >= bytes) {
        return 0;
    }
    vk_eng_destroy_buffer(eng, b);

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
        mt = vk_eng_find_mem_type(eng, req.memoryTypeBits,
            VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT | VK_MEMORY_PROPERTY_HOST_CACHED_BIT);
    } else if (usage & VK_BUFFER_USAGE_VERTEX_BUFFER_BIT) {
        // Prefer Resizable-BAR DEVICE_LOCAL + HOST_VISIBLE VRAM for fast GPU vertex fetches without PCIe round-trips.
        mt = vk_eng_find_mem_type(eng, req.memoryTypeBits,
            VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT | VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    }
    if (mt == UINT32_MAX) {
        mt = vk_eng_find_mem_type(eng, req.memoryTypeBits,
            VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    }
    if (mt == UINT32_MAX) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }

    if (vk_eng_alloc_mem(eng, req.size, mt, &b->mem, &b->allocSize, &b->isDeviceLocal) != 0) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    if (vkBindBufferMemory(eng->device, b->buf, b->mem, 0) != VK_SUCCESS) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    if (vkMapMemory(eng->device, b->mem, 0, allocSize, 0, &b->mapped) != VK_SUCCESS) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    b->capacity = allocSize;
    return 0;
}

int vk_eng_ensure_device_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes, VkBufferUsageFlags usage) {
    if (bytes < 256) bytes = 256;
    if (b->buf && b->capacity >= bytes) {
        return 0;
    }
    vk_eng_destroy_buffer(eng, b);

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
    uint32_t mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT);
    if (mt == UINT32_MAX) {
        mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, 0);
    }
    if (mt == UINT32_MAX) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }

    if (vk_eng_alloc_mem(eng, req.size, mt, &b->mem, &b->allocSize, &b->isDeviceLocal) != 0) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    if (vkBindBufferMemory(eng->device, b->buf, b->mem, 0) != VK_SUCCESS) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    b->capacity = bytes;
    return 0;
}

int vk_eng_ensure_ssbo_host_buffer(VkEngine *eng, GpuBuffer *b, VkDeviceSize bytes) {
    if (bytes < 256) bytes = 256;
    if (b->buf && b->capacity >= bytes) {
        return 0;
    }
    vk_eng_destroy_buffer(eng, b);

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
    uint32_t mt = vk_eng_find_mem_type(eng, req.memoryTypeBits,
        VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT | VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    if (mt == UINT32_MAX) {
        mt = vk_eng_find_mem_type(eng, req.memoryTypeBits,
            VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    }
    if (mt == UINT32_MAX) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }

    if (vk_eng_alloc_mem(eng, req.size, mt, &b->mem, &b->allocSize, &b->isDeviceLocal) != 0) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    if (vkBindBufferMemory(eng->device, b->buf, b->mem, 0) != VK_SUCCESS) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    if (vkMapMemory(eng->device, b->mem, 0, bytes, 0, &b->mapped) != VK_SUCCESS) {
        vk_eng_destroy_buffer(eng, b);
        return -1;
    }
    b->capacity = bytes;
    return 0;
}

void vk_eng_destroy_pt_targets(VkEngine *eng) {
    if (!eng || !eng->device) return;
    vk_eng_destroy_buffer(eng, &eng->ssboPTAccum);
    vk_eng_destroy_buffer(eng, &eng->ssboPTGuide);
    vk_eng_destroy_buffer(eng, &eng->ssboPTOut);
    vk_eng_destroy_buffer(eng, &eng->ssboPTDenoise);
    eng->ptWidth = 0;
    eng->ptHeight = 0;
    eng->ptDescDirty = 1;
}

static int vk_eng_valid_extent(const VkEngine *eng, int w, int h) {
    if (w <= 0 || h <= 0 || w > 16384 || h > 16384) {
        return 0;
    }
    if (eng && eng->maxImageDimension2D > 0) {
        if ((uint32_t)w > eng->maxImageDimension2D || (uint32_t)h > eng->maxImageDimension2D) {
            return 0;
        }
    }
    return 1;
}

int vk_eng_ensure_pt_targets(VkEngine *eng, int w, int h) {
    if (!vk_eng_valid_extent(eng, w, h)) {
        return -1;
    }
    if (eng->ptWidth == w && eng->ptHeight == h && eng->ssboPTAccum.buf != VK_NULL_HANDLE) {
        return 0;
    }
    vkDeviceWaitIdle(eng->device);
    vk_eng_destroy_pt_targets(eng);

    VkDeviceSize pixCount = (VkDeviceSize)w * (VkDeviceSize)h;
    if (vk_eng_ensure_device_buffer(eng, &eng->ssboPTAccum, pixCount * 16, VK_BUFFER_USAGE_STORAGE_BUFFER_BIT) != 0) {
        goto fail;
    }
    if (vk_eng_ensure_device_buffer(eng, &eng->ssboPTGuide, pixCount * 16, VK_BUFFER_USAGE_STORAGE_BUFFER_BIT) != 0) {
        goto fail;
    }
    if (vk_eng_ensure_device_buffer(eng, &eng->ssboPTOut, pixCount * 4,
            VK_BUFFER_USAGE_STORAGE_BUFFER_BIT | VK_BUFFER_USAGE_TRANSFER_SRC_BIT) != 0) {
        goto fail;
    }
    if (vk_eng_ensure_device_buffer(eng, &eng->ssboPTDenoise, pixCount * 16, VK_BUFFER_USAGE_STORAGE_BUFFER_BIT) != 0) {
        goto fail;
    }
    if (vk_eng_ensure_host_buffer(eng, &eng->readbackBuf, pixCount * 4, VK_BUFFER_USAGE_TRANSFER_DST_BIT) != 0) {
        goto fail;
    }
    eng->ptWidth = w;
    eng->ptHeight = h;
    eng->ptDescDirty = 1;
    return 0;

fail:
    vk_eng_destroy_pt_targets(eng);
    return -1;
}

void vk_eng_update_pt_descriptors(VkEngine *eng) {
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

static int create_image_2d(
    VkEngine *eng,
    uint32_t w, uint32_t h,
    VkFormat fmt,
    VkSampleCountFlagBits samples,
    VkImageUsageFlags usage,
    VkImageAspectFlags aspect,
    VkImage *outImg,
    VkDeviceMemory *outMem,
    VkImageView *outView,
    VkDeviceSize *outBytes,
    int *outDevLocal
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
    if (outBytes) *outBytes = 0;
    if (outDevLocal) *outDevLocal = 0;

    if (vkCreateImage(eng->device, &ici, NULL, outImg) != VK_SUCCESS) {
        goto fail;
    }
    VkMemoryRequirements req;
    vkGetImageMemoryRequirements(eng->device, *outImg, &req);
    uint32_t mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT);
    if (mt == UINT32_MAX) {
        mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, 0);
    }
    if (mt == UINT32_MAX) {
        goto fail;
    }
    if (vk_eng_alloc_mem(eng, req.size, mt, outMem, outBytes, outDevLocal) != 0) {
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
    vk_eng_free_mem(eng, outMem, outBytes, outDevLocal);
    return -1;
}

void vk_eng_destroy_targets(VkEngine *eng) {
    VkDevice dev = eng->device;
    if (!dev) return;

    if (eng->mainFB) { vkDestroyFramebuffer(dev, eng->mainFB, NULL); eng->mainFB = VK_NULL_HANDLE; }
    if (eng->pickFB) { vkDestroyFramebuffer(dev, eng->pickFB, NULL); eng->pickFB = VK_NULL_HANDLE; }

    if (eng->msaaColorView) { vkDestroyImageView(dev, eng->msaaColorView, NULL); eng->msaaColorView = VK_NULL_HANDLE; }
    if (eng->msaaColorImg)  { vkDestroyImage(dev, eng->msaaColorImg, NULL); eng->msaaColorImg = VK_NULL_HANDLE; }
    vk_eng_free_mem(eng, &eng->msaaColorMem, &eng->msaaColorBytes, &eng->msaaColorDevLocal);

    if (eng->msaaDepthView) { vkDestroyImageView(dev, eng->msaaDepthView, NULL); eng->msaaDepthView = VK_NULL_HANDLE; }
    if (eng->msaaDepthImg)  { vkDestroyImage(dev, eng->msaaDepthImg, NULL); eng->msaaDepthImg = VK_NULL_HANDLE; }
    vk_eng_free_mem(eng, &eng->msaaDepthMem, &eng->msaaDepthBytes, &eng->msaaDepthDevLocal);

    if (eng->resolveDMABUFFd >= 0) {
        close(eng->resolveDMABUFFd);
        eng->resolveDMABUFFd = -1;
    }
    eng->resolveDMABUFStride = 0;
    eng->resolveDMABUFOffset = 0;
    if (eng->resolveView) { vkDestroyImageView(dev, eng->resolveView, NULL); eng->resolveView = VK_NULL_HANDLE; }
    if (eng->resolveImg)  { vkDestroyImage(dev, eng->resolveImg, NULL); eng->resolveImg = VK_NULL_HANDLE; }
    vk_eng_free_mem(eng, &eng->resolveMem, &eng->resolveBytes, &eng->resolveDevLocal);
    eng->resolveLayout = VK_IMAGE_LAYOUT_UNDEFINED;

    if (eng->pickView) { vkDestroyImageView(dev, eng->pickView, NULL); eng->pickView = VK_NULL_HANDLE; }
    if (eng->pickImg)  { vkDestroyImage(dev, eng->pickImg, NULL); eng->pickImg = VK_NULL_HANDLE; }
    vk_eng_free_mem(eng, &eng->pickMem, &eng->pickBytes, &eng->pickDevLocal);

    if (eng->pickDepthView) { vkDestroyImageView(dev, eng->pickDepthView, NULL); eng->pickDepthView = VK_NULL_HANDLE; }
    if (eng->pickDepthImg)  { vkDestroyImage(dev, eng->pickDepthImg, NULL); eng->pickDepthImg = VK_NULL_HANDLE; }
    vk_eng_free_mem(eng, &eng->pickDepthMem, &eng->pickDepthBytes, &eng->pickDepthDevLocal);

    eng->width = 0;
    eng->height = 0;
}

int vk_eng_ensure_targets(VkEngine *eng, int w, int h) {
    if (!vk_eng_valid_extent(eng, w, h)) {
        return -1;
    }
    if (eng->width == w && eng->height == h && eng->mainFB != VK_NULL_HANDLE) {
        return 0;
    }

    vkDeviceWaitIdle(eng->device);
    vk_eng_destroy_targets(eng);

    if (eng->msaaSamples > VK_SAMPLE_COUNT_1_BIT) {
        if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R8G8B8A8_UNORM,
                eng->msaaSamples, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSIENT_ATTACHMENT_BIT,
                VK_IMAGE_ASPECT_COLOR_BIT, &eng->msaaColorImg, &eng->msaaColorMem, &eng->msaaColorView,
                &eng->msaaColorBytes, &eng->msaaColorDevLocal) != 0) {
            // Retry without transient flag if driver dislikes it
            if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R8G8B8A8_UNORM,
                    eng->msaaSamples, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT,
                    VK_IMAGE_ASPECT_COLOR_BIT, &eng->msaaColorImg, &eng->msaaColorMem, &eng->msaaColorView,
                    &eng->msaaColorBytes, &eng->msaaColorDevLocal) != 0) {
                goto fail;
            }
        }
    }

    if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_D32_SFLOAT,
            eng->msaaSamples, VK_IMAGE_USAGE_DEPTH_STENCIL_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSIENT_ATTACHMENT_BIT,
            VK_IMAGE_ASPECT_DEPTH_BIT, &eng->msaaDepthImg, &eng->msaaDepthMem, &eng->msaaDepthView,
            &eng->msaaDepthBytes, &eng->msaaDepthDevLocal) != 0) {
        if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_D32_SFLOAT,
                eng->msaaSamples, VK_IMAGE_USAGE_DEPTH_STENCIL_ATTACHMENT_BIT,
                VK_IMAGE_ASPECT_DEPTH_BIT, &eng->msaaDepthImg, &eng->msaaDepthMem, &eng->msaaDepthView,
                &eng->msaaDepthBytes, &eng->msaaDepthDevLocal) != 0) {
            goto fail;
        }
    }

    // Create resolveImg with linear DMABUF export when VK_KHR_external_memory_fd +
    // VK_EXT_external_memory_dma_buf are supported so OpenGL EGL can import it zero-copy.
    if (!vk_eng_create_resolve_dmabuf(eng, w, h)) {
        if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R8G8B8A8_UNORM,
                VK_SAMPLE_COUNT_1_BIT, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSFER_SRC_BIT | VK_IMAGE_USAGE_SAMPLED_BIT,
                VK_IMAGE_ASPECT_COLOR_BIT, &eng->resolveImg, &eng->resolveMem, &eng->resolveView,
                &eng->resolveBytes, &eng->resolveDevLocal) != 0) {
            goto fail;
        }
    }
    eng->resolveResizeGen++;
    eng->resolveLayout = VK_IMAGE_LAYOUT_UNDEFINED;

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

    if (vk_eng_ensure_host_buffer(eng, &eng->readbackBuf, (VkDeviceSize)w * (VkDeviceSize)h * 4,
            VK_BUFFER_USAGE_TRANSFER_DST_BIT) != 0) {
        goto fail;
    }

    eng->width = w;
    eng->height = h;
    return 0;

fail:
    vk_eng_destroy_targets(eng);
    return -1;
}

int vk_eng_ensure_pick_targets(VkEngine *eng, int w, int h) {
    if (!vk_eng_valid_extent(eng, w, h)) {
        return -1;
    }
    if (eng->width == w && eng->height == h && eng->pickFB != VK_NULL_HANDLE) {
        return 0;
    }
    if (vk_eng_ensure_targets(eng, w, h) != 0) {
        return -1;
    }
    if (eng->pickFB != VK_NULL_HANDLE) {
        return 0;
    }

    // Lazily allocate pick targets (1x R32_UINT + D32_SFLOAT) only when picking is requested.
    if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_R32_UINT,
            VK_SAMPLE_COUNT_1_BIT, VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSFER_SRC_BIT,
            VK_IMAGE_ASPECT_COLOR_BIT, &eng->pickImg, &eng->pickMem, &eng->pickView,
            &eng->pickBytes, &eng->pickDevLocal) != 0) {
        goto fail;
    }
    if (create_image_2d(eng, (uint32_t)w, (uint32_t)h, VK_FORMAT_D32_SFLOAT,
            VK_SAMPLE_COUNT_1_BIT, VK_IMAGE_USAGE_DEPTH_STENCIL_ATTACHMENT_BIT,
            VK_IMAGE_ASPECT_DEPTH_BIT, &eng->pickDepthImg, &eng->pickDepthMem, &eng->pickDepthView,
            &eng->pickDepthBytes, &eng->pickDepthDevLocal) != 0) {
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

    if (vk_eng_ensure_host_buffer(eng, &eng->pickReadbackBuf, 64, VK_BUFFER_USAGE_TRANSFER_DST_BIT) != 0) {
        goto fail;
    }
    return 0;

fail:
    if (eng->pickFB) { vkDestroyFramebuffer(eng->device, eng->pickFB, NULL); eng->pickFB = VK_NULL_HANDLE; }
    if (eng->pickView) { vkDestroyImageView(eng->device, eng->pickView, NULL); eng->pickView = VK_NULL_HANDLE; }
    if (eng->pickImg)  { vkDestroyImage(eng->device, eng->pickImg, NULL); eng->pickImg = VK_NULL_HANDLE; }
    vk_eng_free_mem(eng, &eng->pickMem, &eng->pickBytes, &eng->pickDevLocal);
    if (eng->pickDepthView) { vkDestroyImageView(eng->device, eng->pickDepthView, NULL); eng->pickDepthView = VK_NULL_HANDLE; }
    if (eng->pickDepthImg)  { vkDestroyImage(eng->device, eng->pickDepthImg, NULL); eng->pickDepthImg = VK_NULL_HANDLE; }
    vk_eng_free_mem(eng, &eng->pickDepthMem, &eng->pickDepthBytes, &eng->pickDepthDevLocal);
    return -1;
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
    eng->resolveDMABUFFd = -1;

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
    eng->hasWideLines = bestFeats.wideLines ? 1 : 0;
    eng->maxLineWidth = (bestProps.limits.lineWidthRange[1] > 1.0f) ? bestProps.limits.lineWidthRange[1] : 1.0f;
    eng->maxImageDimension2D = bestProps.limits.maxImageDimension2D;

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
    if (eng->hasWideLines) {
        enabledFeats.wideLines = VK_TRUE;
    }

    // Probe optional VK_EXT_external_memory_host (zero-copy host readback) and
    // VK_KHR_external_memory_fd + VK_EXT_external_memory_dma_buf (zero-copy DMABUF export).
    const char *devExts[4];
    uint32_t devExtCount = 0;
    {
        int hasMemFd = 0;
        int hasDmaBuf = 0;
        uint32_t extCount = 0;
        if (vkEnumerateDeviceExtensionProperties(eng->physDev, NULL, &extCount, NULL) == VK_SUCCESS && extCount > 0) {
            VkExtensionProperties *exts = (VkExtensionProperties *)calloc(extCount, sizeof(VkExtensionProperties));
            if (exts) {
                if (vkEnumerateDeviceExtensionProperties(eng->physDev, NULL, &extCount, exts) == VK_SUCCESS) {
                    for (uint32_t i = 0; i < extCount; i++) {
                        if (strcmp(exts[i].extensionName, VK_EXT_EXTERNAL_MEMORY_HOST_EXTENSION_NAME) == 0) {
                            eng->hasExtHostMem = 1;
                        } else if (strcmp(exts[i].extensionName, VK_KHR_EXTERNAL_MEMORY_FD_EXTENSION_NAME) == 0) {
                            hasMemFd = 1;
                        } else if (strcmp(exts[i].extensionName, VK_EXT_EXTERNAL_MEMORY_DMA_BUF_EXTENSION_NAME) == 0) {
                            hasDmaBuf = 1;
                        }
                    }
                }
                free(exts);
            }
        }
        if (eng->hasExtHostMem) {
            VkPhysicalDeviceExternalMemoryHostPropertiesEXT hostProps = {0};
            hostProps.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_EXTERNAL_MEMORY_HOST_PROPERTIES_EXT;
            VkPhysicalDeviceProperties2 props2 = {0};
            props2.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PROPERTIES_2;
            props2.pNext = &hostProps;
            vkGetPhysicalDeviceProperties2(eng->physDev, &props2);
            eng->minHostAlign = hostProps.minImportedHostPointerAlignment;
            if (eng->minHostAlign == 0 || (eng->minHostAlign & (eng->minHostAlign - 1)) != 0) {
                eng->hasExtHostMem = 0;
            }
        }
        if (eng->hasExtHostMem) {
            devExts[devExtCount++] = VK_EXT_EXTERNAL_MEMORY_HOST_EXTENSION_NAME;
        }
        if (hasMemFd && hasDmaBuf) {
            devExts[devExtCount++] = VK_KHR_EXTERNAL_MEMORY_FD_EXTENSION_NAME;
            devExts[devExtCount++] = VK_EXT_EXTERNAL_MEMORY_DMA_BUF_EXTENSION_NAME;
            eng->hasExtDMABUF = 1;
        }
    }

    VkDeviceCreateInfo dci = {0};
    dci.sType = VK_STRUCTURE_TYPE_DEVICE_CREATE_INFO;
    dci.queueCreateInfoCount = 1;
    dci.pQueueCreateInfos = &qci;
    dci.pEnabledFeatures = &enabledFeats;
    dci.enabledExtensionCount = devExtCount;
    dci.ppEnabledExtensionNames = devExtCount > 0 ? devExts : NULL;

    if (vkCreateDevice(eng->physDev, &dci, NULL, &eng->device) != VK_SUCCESS) {
        set_err(errBuf, errBufLen, "vkCreateDevice failed");
        vk_engine_destroy(eng);
        return NULL;
    }
    if (eng->hasExtHostMem) {
        eng->pfnGetMemHostProps = (PFN_vkGetMemoryHostPointerPropertiesEXT)
            vkGetDeviceProcAddr(eng->device, "vkGetMemoryHostPointerPropertiesEXT");
        if (!eng->pfnGetMemHostProps) {
            eng->hasExtHostMem = 0;
        }
    }
    if (eng->hasExtDMABUF) {
        eng->pfnGetMemoryFdKHR = (PFN_vkGetMemoryFdKHR)
            vkGetDeviceProcAddr(eng->device, "vkGetMemoryFdKHR");
        if (!eng->pfnGetMemoryFdKHR) {
            eng->hasExtDMABUF = 0;
        }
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
    cbai.commandBufferCount = 2;
    if (vkAllocateCommandBuffers(eng->device, &cbai, eng->frameCmdBufs) != VK_SUCCESS) {
        set_err(errBuf, errBufLen, "vkAllocateCommandBuffers(ring) failed");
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
    for (int i = 0; i < 2; i++) {
        if (vkCreateFence(eng->device, &fci, NULL, &eng->frameFences[i]) != VK_SUCCESS) {
            set_err(errBuf, errBufLen, "vkCreateFence(ring) failed");
            vk_engine_destroy(eng);
            return NULL;
        }
    }

    if (vk_eng_create_render_passes(eng) != 0) {
        set_err(errBuf, errBufLen, "create_render_passes failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    if (vk_eng_create_mesh_descriptors(eng) != 0) {
        set_err(errBuf, errBufLen, "create_mesh_descriptors failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    if (vk_eng_create_pipelines(eng, shaders) != 0) {
        set_err(errBuf, errBufLen, "create_pipelines failed");
        vk_engine_destroy(eng);
        return NULL;
    }

    if (vk_eng_create_pt_pipeline(eng, shaders) != 0) {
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
        vk_eng_destroy_host_import(eng);
        vk_eng_destroy_targets(eng);
        vk_eng_destroy_pt_targets(eng);
        vk_eng_destroy_decal_image(eng);
        vk_eng_destroy_buffer(eng, &eng->uboDecals);
        vk_eng_destroy_buffer(eng, &eng->decalStagingBuf);
        if (eng->decalSampler)   vkDestroySampler(eng->device, eng->decalSampler, NULL);
        if (eng->meshDescPool)   vkDestroyDescriptorPool(eng->device, eng->meshDescPool, NULL);
        if (eng->meshDescLayout) vkDestroyDescriptorSetLayout(eng->device, eng->meshDescLayout, NULL);
        vk_eng_destroy_buffer(eng, &eng->ssboBVHNodes);
        vk_eng_destroy_buffer(eng, &eng->ssboPTTris);
        vk_eng_destroy_buffer(eng, &eng->uboPTParams);
        vk_eng_destroy_buffer(eng, &eng->readbackBuf);
        vk_eng_destroy_buffer(eng, &eng->pickReadbackBuf);
        vk_eng_destroy_buffer(eng, &eng->vbOpaque);
        vk_eng_destroy_buffer(eng, &eng->vbWire);
        vk_eng_destroy_buffer(eng, &eng->vbTranslucent);
        vk_eng_destroy_buffer(eng, &eng->vbGridLines);
        vk_eng_destroy_buffer(eng, &eng->vbOverlayLines);

        if (eng->pipePT)       vkDestroyPipeline(eng->device, eng->pipePT, NULL);
        if (eng->ptPipeLayout) vkDestroyPipelineLayout(eng->device, eng->ptPipeLayout, NULL);
        if (eng->ptDescPool)   vkDestroyDescriptorPool(eng->device, eng->ptDescPool, NULL);
        if (eng->ptDescLayout) vkDestroyDescriptorSetLayout(eng->device, eng->ptDescLayout, NULL);

        if (eng->pipeBg)                   vkDestroyPipeline(eng->device, eng->pipeBg, NULL);
        if (eng->pipeMeshOpaque)           vkDestroyPipeline(eng->device, eng->pipeMeshOpaque, NULL);
        if (eng->pipeMeshWire)             vkDestroyPipeline(eng->device, eng->pipeMeshWire, NULL);
        if (eng->pipeMeshTranslucentBack)  vkDestroyPipeline(eng->device, eng->pipeMeshTranslucentBack, NULL);
        if (eng->pipeMeshTranslucentFront) vkDestroyPipeline(eng->device, eng->pipeMeshTranslucentFront, NULL);
        if (eng->pipeLine)                 vkDestroyPipeline(eng->device, eng->pipeLine, NULL);
        if (eng->pipeLineNoDepth)          vkDestroyPipeline(eng->device, eng->pipeLineNoDepth, NULL);
        if (eng->pipePick)                 vkDestroyPipeline(eng->device, eng->pipePick, NULL);

        if (eng->bgLayout)   vkDestroyPipelineLayout(eng->device, eng->bgLayout, NULL);
        if (eng->meshLayout) vkDestroyPipelineLayout(eng->device, eng->meshLayout, NULL);
        if (eng->lineLayout) vkDestroyPipelineLayout(eng->device, eng->lineLayout, NULL);

        if (eng->mainRenderPass) vkDestroyRenderPass(eng->device, eng->mainRenderPass, NULL);
        if (eng->pickRenderPass) vkDestroyRenderPass(eng->device, eng->pickRenderPass, NULL);

        if (eng->fence)          vkDestroyFence(eng->device, eng->fence, NULL);
        if (eng->frameFences[0]) vkDestroyFence(eng->device, eng->frameFences[0], NULL);
        if (eng->frameFences[1]) vkDestroyFence(eng->device, eng->frameFences[1], NULL);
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

static void add_alloc_stat(VkMemoryStats *out, VkDeviceSize bytes, int devLocal) {
    if (bytes == 0) return;
    out->totalAllocatedBytes += (uint64_t)bytes;
    if (devLocal) {
        out->deviceLocalBytes += (uint64_t)bytes;
    } else {
        out->hostVisibleBytes += (uint64_t)bytes;
    }
}

void vk_engine_memory_stats(const VkEngine *eng, VkMemoryStats *out) {
    if (!out) return;
    memset(out, 0, sizeof(*out));
    if (!eng) return;

    // Render targets
    add_alloc_stat(out, eng->msaaColorBytes, eng->msaaColorDevLocal);
    add_alloc_stat(out, eng->msaaDepthBytes, eng->msaaDepthDevLocal);
    add_alloc_stat(out, eng->resolveBytes, eng->resolveDevLocal);
    add_alloc_stat(out, eng->pickBytes, eng->pickDevLocal);
    add_alloc_stat(out, eng->pickDepthBytes, eng->pickDepthDevLocal);
    out->renderTargetBytes = (uint64_t)(eng->msaaColorBytes + eng->msaaDepthBytes +
        eng->resolveBytes + eng->pickBytes + eng->pickDepthBytes);

    // VBOs
    const GpuBuffer *vbos[5] = {
        &eng->vbOpaque, &eng->vbWire, &eng->vbTranslucent,
        &eng->vbGridLines, &eng->vbOverlayLines
    };
    for (int i = 0; i < 5; i++) {
        add_alloc_stat(out, vbos[i]->allocSize, vbos[i]->isDeviceLocal);
        out->vboBytes += (uint64_t)vbos[i]->allocSize;
    }

    // Decals
    add_alloc_stat(out, eng->decalBytes, eng->decalDevLocal);
    add_alloc_stat(out, eng->uboDecals.allocSize, eng->uboDecals.isDeviceLocal);
    add_alloc_stat(out, eng->decalStagingBuf.allocSize, eng->decalStagingBuf.isDeviceLocal);
    out->decalBytes = (uint64_t)(eng->decalBytes + eng->uboDecals.allocSize + eng->decalStagingBuf.allocSize);

    // Readback
    add_alloc_stat(out, eng->readbackBuf.allocSize, eng->readbackBuf.isDeviceLocal);
    add_alloc_stat(out, eng->pickReadbackBuf.allocSize, eng->pickReadbackBuf.isDeviceLocal);
    out->readbackBytes = (uint64_t)(eng->readbackBuf.allocSize + eng->pickReadbackBuf.allocSize);

    // Path tracer
    const GpuBuffer *pts[7] = {
        &eng->ssboBVHNodes, &eng->ssboPTTris, &eng->ssboPTAccum,
        &eng->ssboPTGuide, &eng->ssboPTOut, &eng->ssboPTDenoise, &eng->uboPTParams
    };
    for (int i = 0; i < 7; i++) {
        add_alloc_stat(out, pts[i]->allocSize, pts[i]->isDeviceLocal);
        out->pathTraceBytes += (uint64_t)pts[i]->allocSize;
    }

    out->activeAllocations = eng->activeAllocations;
}
