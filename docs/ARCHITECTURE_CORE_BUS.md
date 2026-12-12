# Gongjang Core Launcher & Instant Cross-App Bus Architecture

## 1. The Three-Binary Ecosystem Model

Nullpunkt Systems ships domain-specialized engineering instruments as separate binaries supervised by a single shared core launcher:

```
                   ┌──────────────────────────────────────────┐
                   │         gongjang (Core Binary)           │
                   │  - App Launcher & Process Supervisor     │
                   │  - Instant Unix IPC Bus (pkg/bus)        │
                   │  - Shared Live Artifact Store            │
                   │  - Shared Engine Packages                │
                   └─────────────┬──────────────┬─────────────┘
                                 │ Unix Socket  │ Unix Socket
                                 │ (< 0.2 ms)   │ (< 0.2 ms)
                 ┌───────────────▼────┐    ┌────▼───────────────┐
                 │  aperture (App 1)  │    │   trace (App 2)    │
                 │  Aerospace / UAV   │◄──►│   PCB / Circuits   │
                 │  OML, 6-DOF, CAD   │    │  Schematic, Layout │
                 └────────────────────┘    └────────────────────┘
```

1. **`gongjang` (Core Launcher + Instant IPC Broker)**:
   - Discovers and launches installed domain apps (`aperture`, future `trace`, etc.) and injects `GONGJANG_BUS_SOCK` into every launched process.
   - Hosts the local user-owned Unix domain socket broker (`$XDG_RUNTIME_DIR/gongjang/bus.sock`, `0700` dir / `0600` socket — zero external network exposure).
   - Routes sub-millisecond pub/sub events, direct app-to-app RPC calls, and SHA-256 versioned live artifacts (`.np-board`, `.np-assembly`, sensor/actuator frames) between all running apps.
   - Remains completely transparent to end-users: every app works standalone if launched directly, and upgrades automatically into instant multi-app co-simulation whenever the core bus is active.
2. **`aperture` (Aerospace & Mechatronics App)**:
   - Parametric OML lofting, internal structural frames, ISO/AN fasteners, kinematic joints/motors/servos, multi-fidelity aerodynamics/stealth/6-DOF flight, programmable flight controller runtime, MIL-DTL-31000B blueprints, and 360° articulated Cycles/Vulkan studio rendering.
3. **`trace` (Dedicated PCB / Circuit Board App — Next Domain App)**:
   - Schematic capture, multi-layer PCB routing, DRC/ampacity/thermal layout, 3D board viewer (on the exact same `gongjang-core` Vulkan + Gio engine), and live `.np-board` co-simulation over `pkg/bus`.

---

## 2. Core vs. Domain Boundary ("Core Owns Everything Shared")

| Capability | Owner | Package |
| :--- | :--- | :--- |
| App Launcher & Process Supervision | **`gongjang-core`** | `pkg/launcher`, `cmd/gongjang` |
| Instant Cross-App Unix IPC Bus & Artifact Store | **`gongjang-core`** | `pkg/bus` |
| Parametric Internal Frames (Ribs, Spars, Bulkheads, Trays) | **`gongjang-core`** | `pkg/mechatronics` |
| ISO/AN Detail Fasteners, Bolt-Circles, Shear/Bearing & BOM | **`gongjang-core`** | `pkg/mechatronics` |
| Kinematic Joints, Motors, Servos & Linear Actuators | **`gongjang-core`** | `pkg/mechatronics` |
| Cross-App Electronic Board Contract (`.np-board`) & Electrical/Thermal Step | **`gongjang-core`** | `pkg/mechatronics` |
| Real-Time Programmable Controller Runtime, Iron-Bird Bench & C99 Codegen | **`gongjang-core`** | `pkg/controller` |
| Hardware Vulkan 4x MSAA PBR + Live RT, Gio Industrial Chrome, Blueprints, Colab, Vault, Plugin Host | **`gongjang-core`** | `pkg/render`, `pkg/ui`, `pkg/blueprint`, `pkg/colab`, `pkg/vault`, `pkg/plugin` |
| Aircraft OML Lofting, VLM/Panel/Supersonic Aero, Stealth RCS, 6-DOF Flight, 98-item Aerospace OEM Catalog | **`aperture`** | `github.com/NullPunktsystems/Aperture/pkg/...` |
| Schematic Netlist, PCB Copper Routing, Gerber/ODB++, SPICE Solver | **`trace` (future)** | `github.com/NullPunktsystems/Trace/pkg/...` |

---

## 3. Instant Cross-App Wire Protocol (`pkg/bus`)

Framing: newline-delimited JSON (`NDJSON`) over a local `AF_UNIX` stream socket (max message size 16 MiB).

### Standard Topics
- `app.online` / `app.offline` — App lifecycle announcements
- `artifact.updated` — Content-addressed `.np-board` / `.np-assembly` hot-reload notifications
- `sim.sensor_frame` — High-rate (`200–1000 Hz`) sensor telemetry streamed from physics app to controller/PCB app
- `sim.actuator_cmd` — Real-time actuator/motor/servo commands streamed back to physics app
- `sim.thermal_alert` — Electrical/thermal overload or brownout warnings (e.g., overloaded BEC or MOSFET in a 9G pull-up)

### Standard App-to-App RPC Methods (Routed Through Core)
- `board.evaluate_step` — Physics app sends live actuator current & bay ambient temperature to the PCB app; PCB app returns rail voltages, brownout flag, and IC/MOSFET temperatures in `< 1 ms`.
- `board.sync_holes` — PCB app notifies mechanical CAD app that mounting-hole coordinates shifted; CAD app moves bulkhead standoffs/screws and re-runs clash checks immediately.
- `controller.step` — Real-time co-simulation tick delegating control-law execution to an external firmware simulator or controller peer.

---

## 4. Security & Determinism Guarantees

- Socket directory is created `0700` (user-owned) and socket file is `0600` (local user only, zero TCP ports exposed).
- All shared artifacts carry a deterministic `SHA-256` content digest and monotonic revision counter so hot-reloads are idempotent and auditable.
- The embedded programmable controller runtime (`pkg/controller`) is 100% sandboxed (zero filesystem, network, reflection, or unbounded loop access) with strict per-tick instruction budgets (`<= 4096` ops) so untrusted user scripts can never hang a real-time `1000 Hz` control loop.
