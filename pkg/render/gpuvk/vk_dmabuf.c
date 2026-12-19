//go:build linux && cgo

#include "vk_engine_internal.h"
#include <unistd.h>

// Create resolveImg backed by linear DMA-BUF-exportable memory so OpenGL EGL
// can import it zero-copy via EGL_EXT_image_dma_buf_import.
// Returns 1 on success, 0 if unsupported or failed (caller falls back to optimal).
int vk_eng_create_resolve_dmabuf(VkEngine *eng, int w, int h) {
    if (!eng || !eng->hasExtDMABUF || !eng->pfnGetMemoryFdKHR || w <= 0 || h <= 0) {
        return 0;
    }

    VkExternalMemoryImageCreateInfo emici = {0};
    emici.sType = VK_STRUCTURE_TYPE_EXTERNAL_MEMORY_IMAGE_CREATE_INFO;
    emici.handleTypes = VK_EXTERNAL_MEMORY_HANDLE_TYPE_DMA_BUF_BIT_EXT;

    VkImageCreateInfo ici = {0};
    ici.sType = VK_STRUCTURE_TYPE_IMAGE_CREATE_INFO;
    ici.pNext = &emici;
    ici.imageType = VK_IMAGE_TYPE_2D;
    ici.format = VK_FORMAT_R8G8B8A8_UNORM;
    ici.extent.width = (uint32_t)w;
    ici.extent.height = (uint32_t)h;
    ici.extent.depth = 1;
    ici.mipLevels = 1;
    ici.arrayLayers = 1;
    ici.samples = VK_SAMPLE_COUNT_1_BIT;
    ici.tiling = VK_IMAGE_TILING_LINEAR;
    ici.usage = VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT | VK_IMAGE_USAGE_TRANSFER_SRC_BIT | VK_IMAGE_USAGE_SAMPLED_BIT;
    ici.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
    ici.initialLayout = VK_IMAGE_LAYOUT_UNDEFINED;

    VkImage dmImg = VK_NULL_HANDLE;
    VkDeviceMemory dmMem = VK_NULL_HANDLE;
    VkImageView dmView = VK_NULL_HANDLE;
    VkDeviceSize dmBytes = 0;
    int dmDevLocal = 0;
    int dmFd = -1;

    if (vkCreateImage(eng->device, &ici, NULL, &dmImg) != VK_SUCCESS) {
        return 0;
    }

    VkMemoryRequirements req;
    vkGetImageMemoryRequirements(eng->device, dmImg, &req);
    uint32_t mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT);
    if (mt == UINT32_MAX) {
        mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, 0);
    }
    if (mt == UINT32_MAX) {
        goto fail;
    }

    VkExportMemoryAllocateInfo emai = {0};
    emai.sType = VK_STRUCTURE_TYPE_EXPORT_MEMORY_ALLOCATE_INFO;
    emai.handleTypes = VK_EXTERNAL_MEMORY_HANDLE_TYPE_DMA_BUF_BIT_EXT;

    VkMemoryDedicatedAllocateInfo mdai = {0};
    mdai.sType = VK_STRUCTURE_TYPE_MEMORY_DEDICATED_ALLOCATE_INFO;
    mdai.pNext = &emai;
    mdai.image = dmImg;

    VkMemoryAllocateInfo mai = {0};
    mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
    mai.pNext = &mdai;
    mai.allocationSize = req.size;
    mai.memoryTypeIndex = mt;

    if (vkAllocateMemory(eng->device, &mai, NULL, &dmMem) != VK_SUCCESS) {
        goto fail;
    }
    dmBytes = req.size;
    dmDevLocal = (eng->memProps.memoryTypes[mt].propertyFlags & VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT) ? 1 : 0;
    eng->activeAllocations++;

    if (vkBindImageMemory(eng->device, dmImg, dmMem, 0) != VK_SUCCESS) {
        goto fail;
    }

    VkImageViewCreateInfo ivci = {0};
    ivci.sType = VK_STRUCTURE_TYPE_IMAGE_VIEW_CREATE_INFO;
    ivci.image = dmImg;
    ivci.viewType = VK_IMAGE_VIEW_TYPE_2D;
    ivci.format = VK_FORMAT_R8G8B8A8_UNORM;
    ivci.subresourceRange.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    ivci.subresourceRange.levelCount = 1;
    ivci.subresourceRange.layerCount = 1;
    if (vkCreateImageView(eng->device, &ivci, NULL, &dmView) != VK_SUCCESS) {
        goto fail;
    }

    VkImageSubresource sub = {0};
    sub.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
    VkSubresourceLayout subLayout = {0};
    vkGetImageSubresourceLayout(eng->device, dmImg, &sub, &subLayout);
    if (subLayout.rowPitch < (VkDeviceSize)w * 4 ||
        subLayout.rowPitch > (VkDeviceSize)INT32_MAX ||
        subLayout.offset > (VkDeviceSize)INT32_MAX) {
        goto fail;
    }

    VkMemoryGetFdInfoKHR fdInfo = {0};
    fdInfo.sType = VK_STRUCTURE_TYPE_MEMORY_GET_FD_INFO_KHR;
    fdInfo.memory = dmMem;
    fdInfo.handleType = VK_EXTERNAL_MEMORY_HANDLE_TYPE_DMA_BUF_BIT_EXT;
    if (eng->pfnGetMemoryFdKHR(eng->device, &fdInfo, &dmFd) != VK_SUCCESS || dmFd < 0) {
        goto fail;
    }

    eng->resolveImg = dmImg;
    eng->resolveMem = dmMem;
    eng->resolveView = dmView;
    eng->resolveBytes = dmBytes;
    eng->resolveDevLocal = dmDevLocal;
    eng->resolveDMABUFFd = dmFd;
    eng->resolveDMABUFStride = (int32_t)subLayout.rowPitch;
    eng->resolveDMABUFOffset = (int32_t)subLayout.offset;
    return 1;

fail:
    if (dmFd >= 0) close(dmFd);
    if (dmView != VK_NULL_HANDLE) vkDestroyImageView(eng->device, dmView, NULL);
    if (dmImg != VK_NULL_HANDLE) vkDestroyImage(eng->device, dmImg, NULL);
    vk_eng_free_mem(eng, &dmMem, &dmBytes, &dmDevLocal);
    return 0;
}
