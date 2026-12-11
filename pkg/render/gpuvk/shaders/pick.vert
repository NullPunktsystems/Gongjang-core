#version 450

layout(push_constant) uniform MeshPC {
    mat4  mvp;
    vec4  eyePos;
    vec4  slicePlane;
    vec4  overrideColor;
    ivec4 flags; // x = sliceEnabled
} pc;

layout(location = 0) in vec3 inPos;
layout(location = 1) in vec3 inNormal;
layout(location = 2) in vec4 inColor;
layout(location = 3) in vec4 inMat;
layout(location = 4) in vec4 inRim;
layout(location = 5) in uint inPickID;

layout(location = 0) flat out uint vPickID;
layout(location = 1) out float     vClipDist;

void main() {
    vec4 clip = pc.mvp * vec4(inPos, 1.0);
    clip.y = -clip.y;
    gl_Position = clip;
    vPickID     = inPickID;
    vClipDist   = dot(pc.slicePlane.xyz, inPos) + pc.slicePlane.w;
}
