//go:build linux && cgo

#include "vk_engine_internal.h"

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

int vk_eng_create_pt_pipeline(VkEngine *eng, const VkShaderBlobs *sh) {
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
    if (vk_eng_ensure_ssbo_host_buffer(eng, &eng->ssboBVHNodes, 256) != 0) return -1;
    if (vk_eng_ensure_ssbo_host_buffer(eng, &eng->ssboPTTris, 256) != 0) return -1;
    if (vk_eng_ensure_host_buffer(eng, &eng->uboPTParams, sizeof(VkPTParams), VK_BUFFER_USAGE_UNIFORM_BUFFER_BIT) != 0) return -1;
    eng->ptDescDirty = 1;
    return 0;
}

int vk_eng_create_render_passes(VkEngine *eng) {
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

int vk_eng_create_pipelines(VkEngine *eng, const VkShaderBlobs *sh) {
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

        VkDynamicState lineDynStates[3] = {
            VK_DYNAMIC_STATE_VIEWPORT,
            VK_DYNAMIC_STATE_SCISSOR,
            VK_DYNAMIC_STATE_LINE_WIDTH,
        };
        VkPipelineDynamicStateCreateInfo lineDynInfo = {0};
        lineDynInfo.sType = VK_STRUCTURE_TYPE_PIPELINE_DYNAMIC_STATE_CREATE_INFO;
        lineDynInfo.dynamicStateCount = 3;
        lineDynInfo.pDynamicStates = lineDynStates;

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
        gpci.pDynamicState = &lineDynInfo;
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

int vk_eng_create_mesh_descriptors(VkEngine *eng) {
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

    if (vk_eng_ensure_host_buffer(eng, &eng->uboDecals, sizeof(VkDecalUBO), VK_BUFFER_USAGE_UNIFORM_BUFFER_BIT) != 0) {
        return -1;
    }
    memset(eng->uboDecals.mapped, 0, sizeof(VkDecalUBO));

    // Seed with a 1x1 transparent pixel so descriptor set 0 is always valid with zero overhead.
    static const uint8_t emptyPx[4] = {0, 0, 0, 0};
    if (vk_eng_upload_decal_image_data(eng, emptyPx, 1, 1) != 0) {
        return -1;
    }
    return 0;
}
