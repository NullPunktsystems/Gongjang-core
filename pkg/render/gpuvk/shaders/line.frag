#version 450

layout(push_constant) uniform LinePC {
    mat4 mvp;
    vec4 gridCenter;
    vec4 slicePlane;
} pc;

layout(location = 0) in vec3  vWorldPos;
layout(location = 1) in vec4  vColor;
layout(location = 2) in float vFadeRadius;

layout(location = 0) out vec4 outColor;

void main() {
    vec4 col = vColor;
    if (vFadeRadius > 0.0) {
        float d = length(vWorldPos.xy - pc.gridCenter.xy);
        float fade = 1.0 - smoothstep(vFadeRadius * 0.35, vFadeRadius, d);
        fade *= fade;
        // Soften far perspective grazing lines to avoid sub-pixel shimmer
        float fw = length(fwidth(vWorldPos.xy));
        float distFade = 1.0 - smoothstep(0.12, 0.55, fw);
        col.a *= fade * (0.25 + 0.75 * distFade);
        if (col.a <= 0.004) {
            discard;
        }
    }
    outColor = col;
}
