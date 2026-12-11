#version 450

layout(push_constant) uniform LinePC {
    mat4 mvp;
    vec4 gridCenter; // xyz = grid center
    vec4 slicePlane; // xyz = normal, w = d
} pc;

layout(location = 0) in vec3  inPos;
layout(location = 1) in vec4  inColor;
layout(location = 2) in float inFadeRadius;

layout(location = 0) out vec3  vWorldPos;
layout(location = 1) out vec4  vColor;
layout(location = 2) out float vFadeRadius;

void main() {
    vec4 clip = pc.mvp * vec4(inPos, 1.0);
    clip.y = -clip.y;
    gl_Position = clip;
    vWorldPos   = inPos;
    vColor      = inColor;
    vFadeRadius = inFadeRadius;
}
