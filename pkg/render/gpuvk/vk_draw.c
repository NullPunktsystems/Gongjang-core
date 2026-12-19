//go:build linux && cgo

#include "vk_engine_internal.h"

void vk_eng_destroy_decal_image(VkEngine *eng) {
    if (!eng || !eng->device) return;
    if (eng->decalView) {
        vkDestroyImageView(eng->device, eng->decalView, NULL);
        eng->decalView = VK_NULL_HANDLE;
    }
    if (eng->decalImg) {
        vkDestroyImage(eng->device, eng->decalImg, NULL);
        eng->decalImg = VK_NULL_HANDLE;
    }
    vk_eng_free_mem(eng, &eng->decalMem, &eng->decalBytes, &eng->decalDevLocal);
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

int vk_eng_upload_decal_image_data(VkEngine *eng, const uint8_t *rgba, int w, int h) {
    if (!eng || !rgba || w <= 0 || h <= 0 || w > 16384 || h > 16384) return -1;
    if (eng->maxImageDimension2D > 0 && ((uint32_t)w > eng->maxImageDimension2D || (uint32_t)h > eng->maxImageDimension2D)) {
        return -1;
    }
    VkDeviceSize byteLen = (VkDeviceSize)(uint32_t)w * (VkDeviceSize)(uint32_t)h * 4;
    if (byteLen == 0 || byteLen > (VkDeviceSize)SIZE_MAX) return -1;
    VkDevice dev = eng->device;

    if (eng->decalImg == VK_NULL_HANDLE || eng->decalImgWidth != w || eng->decalImgHeight != h) {
        vkDeviceWaitIdle(dev);

        VkImage newImg = VK_NULL_HANDLE;
        VkDeviceMemory newMem = VK_NULL_HANDLE;
        VkImageView newView = VK_NULL_HANDLE;
        VkDeviceSize newBytes = 0;
        int newDevLocal = 0;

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
        if (vkCreateImage(dev, &ici, NULL, &newImg) != VK_SUCCESS) {
            return -1;
        }

        VkMemoryRequirements req;
        vkGetImageMemoryRequirements(dev, newImg, &req);
        uint32_t mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT);
        if (mt == UINT32_MAX) {
            mt = vk_eng_find_mem_type(eng, req.memoryTypeBits, 0);
        }
        if (mt == UINT32_MAX || vk_eng_alloc_mem(eng, req.size, mt, &newMem, &newBytes, &newDevLocal) != 0) {
            vkDestroyImage(dev, newImg, NULL);
            return -1;
        }
        if (vkBindImageMemory(dev, newImg, newMem, 0) != VK_SUCCESS) {
            vkDestroyImage(dev, newImg, NULL);
            vk_eng_free_mem(eng, &newMem, &newBytes, &newDevLocal);
            return -1;
        }

        VkImageViewCreateInfo ivci = {0};
        ivci.sType = VK_STRUCTURE_TYPE_IMAGE_VIEW_CREATE_INFO;
        ivci.image = newImg;
        ivci.viewType = VK_IMAGE_VIEW_TYPE_2D;
        ivci.format = VK_FORMAT_R8G8B8A8_UNORM;
        ivci.subresourceRange.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
        ivci.subresourceRange.baseMipLevel = 0;
        ivci.subresourceRange.levelCount = 1;
        ivci.subresourceRange.baseArrayLayer = 0;
        ivci.subresourceRange.layerCount = 1;
        if (vkCreateImageView(dev, &ivci, NULL, &newView) != VK_SUCCESS) {
            vkDestroyImage(dev, newImg, NULL);
            vk_eng_free_mem(eng, &newMem, &newBytes, &newDevLocal);
            return -1;
        }

        vk_eng_destroy_decal_image(eng);
        eng->decalImg = newImg;
        eng->decalMem = newMem;
        eng->decalView = newView;
        eng->decalBytes = newBytes;
        eng->decalDevLocal = newDevLocal;
        eng->decalImgWidth = w;
        eng->decalImgHeight = h;
        update_mesh_descriptors(eng);
    }

    if (vk_eng_ensure_host_buffer(eng, &eng->decalStagingBuf, byteLen, VK_BUFFER_USAGE_TRANSFER_SRC_BIT) != 0) {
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

static int upload_vbo(VkEngine *eng, GpuBuffer *b, const void *data, size_t count, size_t elemSize) {
    if (count == 0) {
        b->count = 0;
        return 0;
    }
    if (!data || elemSize == 0 || count > UINT32_MAX || count > SIZE_MAX / elemSize) {
        return -1;
    }
    VkDeviceSize bytes = (VkDeviceSize)count * (VkDeviceSize)elemSize;
    if (vk_eng_ensure_host_buffer(eng, b, bytes, VK_BUFFER_USAGE_VERTEX_BUFFER_BIT) != 0) {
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

int vk_engine_upload_theme_buffers(
    VkEngine *eng,
    const VkMeshVertex *translucentVerts, size_t translucentCount,
    const VkLineVertex *gridLines, size_t gridCount,
    const VkLineVertex *overlayLines, size_t overlayCount
) {
    if (!eng) return -1;
    if (upload_vbo(eng, &eng->vbTranslucent, translucentVerts, translucentCount, sizeof(VkMeshVertex)) != 0) return -1;
    if (upload_vbo(eng, &eng->vbGridLines, gridLines, gridCount, sizeof(VkLineVertex)) != 0) return -1;
    if (upload_vbo(eng, &eng->vbOverlayLines, overlayLines, overlayCount, sizeof(VkLineVertex)) != 0) return -1;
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
            if (vk_eng_upload_decal_image_data(eng, emptyPx, 1, 1) != 0) return -1;
        }
        return 0;
    }
    return vk_eng_upload_decal_image_data(eng, atlasRGBA, atlasWidth, atlasHeight);
}

void vk_eng_destroy_host_import(VkEngine *eng) {
    if (!eng || !eng->device) return;
    if (eng->hostImportBuf) {
        vkDestroyBuffer(eng->device, eng->hostImportBuf, NULL);
        eng->hostImportBuf = VK_NULL_HANDLE;
    }
    if (eng->hostImportMem) {
        vkFreeMemory(eng->device, eng->hostImportMem, NULL);
        eng->hostImportMem = VK_NULL_HANDLE;
        if (eng->activeAllocations > 0) {
            eng->activeAllocations--;
        }
    }
    eng->hostImportPtr = NULL;
    eng->hostImportSize = 0;
}

int vk_eng_ensure_host_import(VkEngine *eng, void *hostPtr, VkDeviceSize bytes) {
    if (!eng || !eng->hasExtHostMem || !eng->pfnGetMemHostProps || !hostPtr || bytes == 0) {
        return -1;
    }
    VkDeviceSize align = eng->minHostAlign;
    if (align == 0 || ((uintptr_t)hostPtr & (uintptr_t)(align - 1)) != 0 || (bytes & (align - 1)) != 0) {
        return -1;
    }
    if (eng->hostImportBuf && eng->hostImportPtr == hostPtr && eng->hostImportSize == bytes) {
        return 0;
    }
    vk_eng_destroy_host_import(eng);

    VkExternalMemoryBufferCreateInfo embci = {0};
    embci.sType = VK_STRUCTURE_TYPE_EXTERNAL_MEMORY_BUFFER_CREATE_INFO;
    embci.handleTypes = VK_EXTERNAL_MEMORY_HANDLE_TYPE_HOST_ALLOCATION_BIT_EXT;

    VkBufferCreateInfo bci = {0};
    bci.sType = VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO;
    bci.pNext = &embci;
    bci.size = bytes;
    bci.usage = VK_BUFFER_USAGE_TRANSFER_DST_BIT;
    bci.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
    if (vkCreateBuffer(eng->device, &bci, NULL, &eng->hostImportBuf) != VK_SUCCESS) {
        return -1;
    }

    VkMemoryRequirements req;
    vkGetBufferMemoryRequirements(eng->device, eng->hostImportBuf, &req);
    if (req.size > bytes) {
        vk_eng_destroy_host_import(eng);
        return -1;
    }
    if (req.alignment > 0 && ((uintptr_t)hostPtr & (uintptr_t)(req.alignment - 1)) != 0) {
        vk_eng_destroy_host_import(eng);
        return -1;
    }

    VkMemoryHostPointerPropertiesEXT hpProps = {0};
    hpProps.sType = VK_STRUCTURE_TYPE_MEMORY_HOST_POINTER_PROPERTIES_EXT;
    if (eng->pfnGetMemHostProps(eng->device, VK_EXTERNAL_MEMORY_HANDLE_TYPE_HOST_ALLOCATION_BIT_EXT, hostPtr, &hpProps) != VK_SUCCESS) {
        vk_eng_destroy_host_import(eng);
        return -1;
    }
    uint32_t validBits = req.memoryTypeBits & hpProps.memoryTypeBits;
    uint32_t mt = vk_eng_find_mem_type(eng, validBits, VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT | VK_MEMORY_PROPERTY_HOST_CACHED_BIT);
    if (mt == UINT32_MAX) {
        mt = vk_eng_find_mem_type(eng, validBits, VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT | VK_MEMORY_PROPERTY_HOST_COHERENT_BIT);
    }
    if (mt == UINT32_MAX) {
        vk_eng_destroy_host_import(eng);
        return -1;
    }

    VkImportMemoryHostPointerInfoEXT impInfo = {0};
    impInfo.sType = VK_STRUCTURE_TYPE_IMPORT_MEMORY_HOST_POINTER_INFO_EXT;
    impInfo.handleType = VK_EXTERNAL_MEMORY_HANDLE_TYPE_HOST_ALLOCATION_BIT_EXT;
    impInfo.pHostPointer = hostPtr;

    VkMemoryAllocateInfo mai = {0};
    mai.sType = VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO;
    mai.pNext = &impInfo;
    mai.allocationSize = bytes;
    mai.memoryTypeIndex = mt;
    if (vkAllocateMemory(eng->device, &mai, NULL, &eng->hostImportMem) != VK_SUCCESS) {
        vk_eng_destroy_host_import(eng);
        return -1;
    }
    eng->activeAllocations++;
    if (vkBindBufferMemory(eng->device, eng->hostImportBuf, eng->hostImportMem, 0) != VK_SUCCESS) {
        vk_eng_destroy_host_import(eng);
        return -1;
    }
    eng->hostImportPtr = hostPtr;
    eng->hostImportSize = bytes;
    return 0;
}

static int render_main_to_buffer(VkEngine *eng, const VkFrameParams *p, VkBuffer dstBuf) {
    uint32_t slot = eng->frameSlot & 1u;
    eng->frameSlot = slot ^ 1u;
    VkCommandBuffer cmd = eng->frameCmdBufs[slot];
    VkFence fence = eng->frameFences[slot];

    vkResetFences(eng->device, 1, &fence);
    vkResetCommandBuffer(cmd, 0);

    VkCommandBufferBeginInfo bi = {0};
    bi.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO;
    bi.flags = VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT;
    if (vkBeginCommandBuffer(cmd, &bi) != VK_SUCCESS) return -1;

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

    vkCmdBeginRenderPass(cmd, &rpbi, VK_SUBPASS_CONTENTS_INLINE);

    VkViewport vp = {0.0f, 0.0f, (float)eng->width, (float)eng->height, 0.0f, 1.0f};
    VkRect2D   sc = {{0, 0}, {(uint32_t)eng->width, (uint32_t)eng->height}};
    vkCmdSetViewport(cmd, 0, 1, &vp);
    vkCmdSetScissor(cmd, 0, 1, &sc);

    VkPipeline lastPipe = VK_NULL_HANDLE;
    int meshDescBound = 0;

    // 1. Studio horizon / atmospheric sky background
    {
        BgPushConst bgPC;
        memcpy(bgPC.topColor, p->bgTop, sizeof(bgPC.topColor));
        memcpy(bgPC.midColor, p->bgMid, sizeof(bgPC.midColor));
        memcpy(bgPC.botColor, p->bgBot, sizeof(bgPC.botColor));
        vkCmdBindPipeline(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeBg);
        lastPipe = eng->pipeBg;
        vkCmdPushConstants(cmd, eng->bgLayout, VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(bgPC), &bgPC);
        vkCmdDraw(cmd, 3, 1, 0, 0);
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
        vkCmdBindPipeline(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshOpaque);
        lastPipe = eng->pipeMeshOpaque;
        vkCmdBindDescriptorSets(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->meshLayout, 0, 1, &eng->meshDescSet, 0, NULL);
        meshDescBound = 1;
        vkCmdPushConstants(cmd, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(mpc), &mpc);
        vkCmdBindVertexBuffers(cmd, 0, 1, &eng->vbOpaque.buf, &zeroOff);
        vkCmdDraw(cmd, eng->vbOpaque.count, 1, 0, 0);
    }

    // 3. Wireframe HLR overlay
    if (p->hasWire && eng->hasWireMode && eng->pipeMeshWire && eng->vbWire.count > 0) {
        MeshPushConst wpc = mpc;
        wpc.flags[1] = 0;
        wpc.flags[2] = 1;
        vkCmdBindPipeline(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshWire);
        lastPipe = eng->pipeMeshWire;
        if (!meshDescBound) {
            vkCmdBindDescriptorSets(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->meshLayout, 0, 1, &eng->meshDescSet, 0, NULL);
            meshDescBound = 1;
        }
        vkCmdPushConstants(cmd, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(wpc), &wpc);
        vkCmdBindVertexBuffers(cmd, 0, 1, &eng->vbWire.buf, &zeroOff);
        vkCmdDraw(cmd, eng->vbWire.count, 1, 0, 0);
    }

    // 4. Studio floor grid + datum axes (depth-tested against opaque aircraft)
    if (eng->vbGridLines.count > 0) {
        LinePushConst lpc = {0};
        memcpy(lpc.mvp, p->mvp, sizeof(lpc.mvp));
        memcpy(lpc.gridCenter, p->gridCenter, sizeof(lpc.gridCenter));
        if (lastPipe != eng->pipeLine) {
            vkCmdBindPipeline(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeLine);
            lastPipe = eng->pipeLine;
        }
        vkCmdSetLineWidth(cmd, 1.0f);
        vkCmdPushConstants(cmd, eng->lineLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(lpc), &lpc);
        vkCmdBindVertexBuffers(cmd, 0, 1, &eng->vbGridLines.buf, &zeroOff);
        vkCmdDraw(cmd, eng->vbGridLines.count, 1, 0, 0);
    }

    // 5. Translucent meshes: two-pass back-then-front culling (zero canopy zebra artifacts)
    if (eng->vbTranslucent.count > 0) {
        MeshPushConst tpc = mpc;
        tpc.flags[1] = 0;
        tpc.flags[2] = 0;
        if (!meshDescBound) {
            vkCmdBindDescriptorSets(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->meshLayout, 0, 1, &eng->meshDescSet, 0, NULL);
            meshDescBound = 1;
        }
        vkCmdPushConstants(cmd, eng->meshLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(tpc), &tpc);
        vkCmdBindVertexBuffers(cmd, 0, 1, &eng->vbTranslucent.buf, &zeroOff);

        vkCmdBindPipeline(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshTranslucentBack);
        vkCmdDraw(cmd, eng->vbTranslucent.count, 1, 0, 0);

        vkCmdBindPipeline(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeMeshTranslucentFront);
        lastPipe = eng->pipeMeshTranslucentFront;
        vkCmdDraw(cmd, eng->vbTranslucent.count, 1, 0, 0);
    }

    // 6. Overlay lines (CAD hard edges, streamlines, loops, and wide selection outlines)
    if (eng->vbOverlayLines.count > 0) {
        LinePushConst lpc = {0};
        memcpy(lpc.mvp, p->mvp, sizeof(lpc.mvp));
        if (lastPipe != eng->pipeLine) {
            vkCmdBindPipeline(cmd, VK_PIPELINE_BIND_POINT_GRAPHICS, eng->pipeLine);
            lastPipe = eng->pipeLine;
        }
        vkCmdPushConstants(cmd, eng->lineLayout, VK_SHADER_STAGE_VERTEX_BIT | VK_SHADER_STAGE_FRAGMENT_BIT, 0, sizeof(lpc), &lpc);
        vkCmdBindVertexBuffers(cmd, 0, 1, &eng->vbOverlayLines.buf, &zeroOff);

        uint32_t selStart = p->selLineStart;
        if (selStart > eng->vbOverlayLines.count) {
            selStart = eng->vbOverlayLines.count;
        }
        if (selStart > 0) {
            vkCmdSetLineWidth(cmd, 1.0f);
            vkCmdDraw(cmd, selStart, 1, 0, 0);
        }
        if (selStart < eng->vbOverlayLines.count) {
            float selWidth = 1.0f;
            if (eng->hasWideLines && eng->maxLineWidth >= 2.0f) {
                selWidth = (eng->maxLineWidth < 3.0f) ? eng->maxLineWidth : 3.0f;
            }
            vkCmdSetLineWidth(cmd, selWidth);
            vkCmdDraw(cmd, eng->vbOverlayLines.count - selStart, 1, selStart, 0);
            vkCmdSetLineWidth(cmd, 1.0f);
        }
    }

    vkCmdEndRenderPass(cmd);

    if (dstBuf != VK_NULL_HANDLE) {
        // Copy resolved RGBA8 image -> persistently-mapped host-coherent staging buffer
        VkBufferImageCopy region = {0};
        region.imageSubresource.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
        region.imageSubresource.mipLevel = 0;
        region.imageSubresource.baseArrayLayer = 0;
        region.imageSubresource.layerCount = 1;
        region.imageExtent.width = (uint32_t)eng->width;
        region.imageExtent.height = (uint32_t)eng->height;
        region.imageExtent.depth = 1;
        vkCmdCopyImageToBuffer(cmd, eng->resolveImg, VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL,
            dstBuf, 1, &region);
        eng->resolveLayout = VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL;
    } else {
        // Zero-copy GPU-only path: transition resolveImg for external/shader sampling without CPU readback.
        VkImageMemoryBarrier barrier = {0};
        barrier.sType = VK_STRUCTURE_TYPE_IMAGE_MEMORY_BARRIER;
        barrier.oldLayout = VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL;
        barrier.newLayout = (eng->resolveDMABUFFd >= 0) ? VK_IMAGE_LAYOUT_GENERAL : VK_IMAGE_LAYOUT_SHADER_READ_ONLY_OPTIMAL;
        barrier.srcQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED;
        barrier.dstQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED;
        barrier.image = eng->resolveImg;
        barrier.subresourceRange.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT;
        barrier.subresourceRange.baseMipLevel = 0;
        barrier.subresourceRange.levelCount = 1;
        barrier.subresourceRange.baseArrayLayer = 0;
        barrier.subresourceRange.layerCount = 1;
        barrier.srcAccessMask = VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT;
        barrier.dstAccessMask = (eng->resolveDMABUFFd >= 0) ? VK_ACCESS_MEMORY_READ_BIT : VK_ACCESS_SHADER_READ_BIT;
        vkCmdPipelineBarrier(
            cmd,
            VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT,
            (eng->resolveDMABUFFd >= 0) ? VK_PIPELINE_STAGE_BOTTOM_OF_PIPE_BIT : VK_PIPELINE_STAGE_FRAGMENT_SHADER_BIT,
            0,
            0, NULL,
            0, NULL,
            1, &barrier
        );
        eng->resolveLayout = barrier.newLayout;
    }

    if (vkEndCommandBuffer(cmd) != VK_SUCCESS) return -1;

    VkSubmitInfo si = {0};
    si.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO;
    si.commandBufferCount = 1;
    si.pCommandBuffers = &cmd;
    if (vkQueueSubmit(eng->queue, 1, &si, fence) != VK_SUCCESS) return -1;
    if (vkWaitForFences(eng->device, 1, &fence, VK_TRUE, UINT64_MAX) != VK_SUCCESS) return -1;
    return 0;
}

int vk_engine_render_mapped(VkEngine *eng, const VkFrameParams *p, const uint8_t **outMapped, size_t *outBytes) {
    if (!eng || !p || !outMapped || !outBytes) return -1;
    if (vk_eng_ensure_targets(eng, p->width, p->height) != 0) return -1;
    if (render_main_to_buffer(eng, p, eng->readbackBuf.buf) != 0) return -1;

    *outMapped = (const uint8_t *)eng->readbackBuf.mapped;
    *outBytes = (size_t)eng->width * (size_t)eng->height * 4;
    return 0;
}

int vk_engine_render_direct(
    VkEngine *eng,
    const VkFrameParams *p,
    uint8_t *hostDst,
    size_t hostCap,
    const uint8_t **outMapped,
    size_t *outBytes,
    int *outUsedDirect
) {
    if (!eng || !p || !outMapped || !outBytes || !outUsedDirect) return -1;
    *outUsedDirect = 0;
    if (vk_eng_ensure_targets(eng, p->width, p->height) != 0) return -1;

    VkDeviceSize needBytes = (VkDeviceSize)(uint32_t)eng->width * (VkDeviceSize)(uint32_t)eng->height * 4;
    if (hostDst && hostCap >= (size_t)needBytes && vk_eng_ensure_host_import(eng, hostDst, needBytes) == 0) {
        if (render_main_to_buffer(eng, p, eng->hostImportBuf) != 0) {
            vk_eng_destroy_host_import(eng);
            return -1;
        }
        *outMapped = NULL;
        *outBytes = (size_t)needBytes;
        *outUsedDirect = 1;
        return 0;
    }
    if (render_main_to_buffer(eng, p, eng->readbackBuf.buf) != 0) return -1;
    *outMapped = (const uint8_t *)eng->readbackBuf.mapped;
    *outBytes = (size_t)needBytes;
    return 0;
}

int vk_engine_render(VkEngine *eng, const VkFrameParams *p, uint8_t *dstRGBA) {
    if (!dstRGBA) return -1;
    const uint8_t *mapped = NULL;
    size_t bytes = 0;
    if (vk_engine_render_mapped(eng, p, &mapped, &bytes) != 0) return -1;
    memcpy(dstRGBA, mapped, bytes);
    return 0;
}

int vk_engine_export_resolve_image(const VkEngine *eng, VkExportedImage *out) {
    if (!eng || !out || eng->resolveImg == VK_NULL_HANDLE || eng->width <= 0 || eng->height <= 0) {
        return -1;
    }
    out->vkImage  = (uint64_t)(uintptr_t)eng->resolveImg;
    out->vkView   = (uint64_t)(uintptr_t)eng->resolveView;
    out->vkFormat = (int32_t)VK_FORMAT_R8G8B8A8_UNORM;
    out->vkLayout = (int32_t)eng->resolveLayout;
    out->width    = (int32_t)eng->width;
    out->height   = (int32_t)eng->height;
    return 0;
}

int vk_engine_export_dmabuf(const VkEngine *eng, VkExportedDMABUF *out) {
    if (!eng || !out || eng->resolveDMABUFFd < 0 || eng->width <= 0 || eng->height <= 0 || eng->resolveDMABUFStride < eng->width * 4) {
        return -1;
    }
    out->fd        = eng->resolveDMABUFFd;
    out->width     = (int32_t)eng->width;
    out->height    = (int32_t)eng->height;
    out->stride    = eng->resolveDMABUFStride;
    out->offset    = eng->resolveDMABUFOffset;
    out->fourcc    = (uint32_t)'A' | ((uint32_t)'B' << 8) | ((uint32_t)'2' << 16) | ((uint32_t)'4' << 24);
    out->modifier  = 0; // DRM_FORMAT_MOD_LINEAR
    out->resizeGen = eng->resolveResizeGen;
    return 0;
}

int vk_engine_render_gpu(VkEngine *eng, const VkFrameParams *p, VkExportedImage *outExport) {
    if (!eng || !p) return -1;
    if (vk_eng_ensure_targets(eng, p->width, p->height) != 0) return -1;
    if (render_main_to_buffer(eng, p, VK_NULL_HANDLE) != 0) return -1;
    if (outExport) {
        return vk_engine_export_resolve_image(eng, outExport);
    }
    return 0;
}

int vk_engine_pick(VkEngine *eng, const VkFrameParams *p, int x, int y, uint32_t *outPickID) {
    if (!eng || !p || !outPickID) return -1;
    *outPickID = 0;
    if (p->width <= 0 || p->height <= 0) return -1;
    if (x < 0 || y < 0 || x >= p->width || y >= p->height) return 0;
    if (vk_eng_ensure_pick_targets(eng, p->width, p->height) != 0) return -1;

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
    if (p->width <= 0 || p->height <= 0 || x0 < 0 || y0 < 0 || rw > p->width - x0 || rh > p->height - y0) return -1;
    if (vk_eng_ensure_pick_targets(eng, p->width, p->height) != 0) return -1;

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
    if ((nodeCount > 0 && !nodes) || (triCount > 0 && !tris)) return -1;
    if (nodeCount > UINT32_MAX || nodeCount > SIZE_MAX / sizeof(VkBVHNode)) return -1;
    if (triCount > UINT32_MAX || triCount > SIZE_MAX / sizeof(VkPTTri)) return -1;
    vkDeviceWaitIdle(eng->device);

    VkDeviceSize nodeBytes = (VkDeviceSize)nodeCount * sizeof(VkBVHNode);
    VkDeviceSize triBytes  = (VkDeviceSize)triCount * sizeof(VkPTTri);

    if (vk_eng_ensure_ssbo_host_buffer(eng, &eng->ssboBVHNodes, nodeBytes) != 0) return -1;
    if (vk_eng_ensure_ssbo_host_buffer(eng, &eng->ssboPTTris, triBytes) != 0) return -1;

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
    if (vk_eng_ensure_pt_targets(eng, p->width, p->height) != 0) return -1;
    if (eng->ptDescDirty) {
        vk_eng_update_pt_descriptors(eng);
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
