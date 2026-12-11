#version 450

layout(push_constant) uniform MeshPC {
    mat4  mvp;
    vec4  eyePos;
    vec4  slicePlane;
    vec4  overrideColor;
    ivec4 flags; // x = sliceEnabled
} pc;

layout(location = 0) flat in uint vPickID;
layout(location = 1) in float     vClipDist;

layout(location = 0) out uint outPickID;

void main() {
    if (pc.flags.x != 0 && vClipDist < 0.0) {
        discard;
    }
    if (vPickID == 0u) {
        discard;
    }
    outPickID = vPickID;
}
