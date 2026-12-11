#version 450

layout(push_constant) uniform MeshPC {
    mat4  mvp;
    vec4  eyePos;        // xyz = camera eye
    vec4  slicePlane;    // xyz = normal, w = d
    vec4  overrideColor; // used for wireframe HLR pass
    ivec4 flags;         // x=sliceEnabled, y=colormapID, z=wireOverride, w=unused
} pc;

layout(location = 0) in vec3 inPos;
layout(location = 1) in vec3 inNormal;
layout(location = 2) in vec4 inColor;
layout(location = 3) in vec4 inMat;    // (metallic, roughness, specBoost, scalarT)
layout(location = 4) in vec4 inRim;    // (rimR, rimG, rimB, rimStrength)
layout(location = 5) in uint inPickID;

layout(location = 0) out vec3  vWorldPos;
layout(location = 1) out vec3  vNormal;
layout(location = 2) out vec4  vColor;
layout(location = 3) out vec4  vMat;
layout(location = 4) out vec4  vRim;
layout(location = 5) out float vClipDist;

void main() {
    vec4 clip = pc.mvp * vec4(inPos, 1.0);
    // Flip Y from Y-up CAD/camera convention to Vulkan Y-down framebuffer (matches Go image.RGBA)
    clip.y = -clip.y;
    gl_Position = clip;

    vWorldPos = inPos;
    vNormal   = inNormal;
    vColor    = inColor;
    vMat      = inMat;
    vRim      = inRim;
    vClipDist = dot(pc.slicePlane.xyz, inPos) + pc.slicePlane.w;
}
