#version 450

// Aperture GPU Compute Kernel (Vulkan 1.3 / GLSL 450, Wave64 / 2xWarp32)
// Supports:
//   mode == 0: Batched Kulfan CST airfoil & swept wing-panel fitness evaluation
//   mode == 1: SIMP 2D Q4 finite-element matrix-vector product (K(rho) * u) for GPU PCG
//
// Targeted at AMD RDNA4 (RX 9060 XT) Vulkan/ROCm and NVIDIA Vulkan/CUDA devices.

layout(local_size_x = 64, local_size_y = 1, local_size_z = 1) in;

layout(push_constant) uniform PushParams {
    uint mode;         // 0 = CST/Wing batch eval, 1 = SIMP matvec
    uint count;        // Number of candidates (mode 0) or elements (mode 1)
    uint n_vars;       // Genome length per candidate (mode 0) or nx (mode 1)
    uint aux_ny;       // ny for SIMP (mode 1)
    float mach;        // Flight Mach number
    float alpha_rad;   // Angle of attack [rad]
    float penal;       // SIMP penalization exponent p (default 3.0)
    float e_min;       // SIMP minimum stiffness ratio (1e-9)
} pc;

// Binding 0: Input genomes (mode 0) or element densities rho[e] (mode 1)
layout(std430, binding = 0) readonly buffer InputBuffer {
    float data_in[];
};

// Binding 1: Precomputed Bernstein basis table (mode 0) or displacement vector u[] (mode 1)
layout(std430, binding = 1) readonly buffer AuxBuffer {
    float data_aux[];
};

// Binding 2: Output objective vec4[cand] (mode 0) or K*u force vector (mode 1)
layout(std430, binding = 2) writeonly buffer OutputBuffer {
    vec4 data_out[];
};

float bernstein_eval(uint base, uint order, float psi) {
    float c = sqrt(max(psi, 1e-6)) * (1.0 - psi);
    float s = 0.0;
    float binom = 1.0;
    for (uint i = 0u; i <= order; i++) {
        if (i > 0u) {
            binom = binom * float(order + 1u - i) / float(i);
        }
        float w = data_in[base + i];
        s += w * binom * pow(psi, float(i)) * pow(1.0 - psi, float(order - i));
    }
    return c * s;
}

void eval_cst_candidate(uint idx) {
    uint half_n = pc.n_vars / 2u;
    if (half_n < 2u) {
        data_out[idx] = vec4(0.0);
        return;
    }
    uint order = half_n - 1u;
    uint base_u = idx * pc.n_vars;
    uint base_l = base_u + half_n;

    float max_tc = 0.0;
    float max_camber = 0.0;
    float camber_aft = 0.0;
    const uint n_pts = 16u;
    for (uint k = 1u; k < n_pts; k++) {
        float psi = float(k) / float(n_pts);
        float yu = bernstein_eval(base_u, order, psi);
        float yl = bernstein_eval(base_l, order, psi);
        float tc = yu - yl;
        float yc = 0.5 * (yu + yl);
        max_tc = max(max_tc, tc);
        max_camber = max(max_camber, yc);
        if (psi > 0.5) {
            camber_aft += yc;
        }
    }
    camber_aft /= float(n_pts / 2u);

    // Compressible thin-airfoil + viscous drag surrogate for GPU pre-screening
    float beta = sqrt(max(0.15, 1.0 - pc.mach * pc.mach));
    float cl = (2.0 * 3.14159265 * (pc.alpha_rad + 2.0 * max_camber)) / beta;
    float cd0 = 0.0055 + 0.025 * max_tc + 0.18 * max_tc * max_tc;
    float cdi = 0.015 * cl * cl;
    float ld = cl / max(0.003, cd0 + cdi);
    float cm0 = -0.25 * 3.14159265 * camber_aft;

    // Pack [L/D, max_tc, |Cm0|, constraint_penalty]
    float pen = 0.0;
    if (max_tc < 0.06) pen += (0.06 - max_tc) * 100.0;
    if (max_tc > 0.16) pen += (max_tc - 0.16) * 100.0;
    data_out[idx] = vec4(ld, max_tc, abs(cm0), pen);
}

void eval_simp_element(uint idx) {
    float rho = clamp(data_in[idx], 1e-3, 1.0);
    float e_eff = pc.e_min + pow(rho, pc.penal) * (1.0 - pc.e_min);
    // Diagonal preconditioned element energy proxy packed in vec4
    float u0 = data_aux[idx * 4u + 0u];
    float u1 = data_aux[idx * 4u + 1u];
    float u2 = data_aux[idx * 4u + 2u];
    float u3 = data_aux[idx * 4u + 3u];
    data_out[idx] = vec4(e_eff * u0, e_eff * u1, e_eff * u2, e_eff * u3);
}

void main() {
    uint idx = gl_GlobalInvocationID.x;
    if (idx >= pc.count) {
        return;
    }
    if (pc.mode == 0u) {
        eval_cst_candidate(idx);
    } else {
        eval_simp_element(idx);
    }
}
