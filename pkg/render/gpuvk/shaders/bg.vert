#version 450

layout(location = 0) out vec2 vUV;

void main() {
    // Fullscreen triangle covering [-1, 1] x [-1, 1] in Vulkan clip space (Y down)
    vec2 pos[3] = vec2[](
        vec2(-1.0, -1.0),
        vec2( 3.0, -1.0),
        vec2(-1.0,  3.0)
    );
    vec2 p = pos[gl_VertexIndex];
    gl_Position = vec4(p, 0.99999, 1.0);
    // Do not clamp here so vertex 1/2 interpolate cleanly to [0, 1] across viewport.
    vUV = (p + 1.0) * 0.5;
}
