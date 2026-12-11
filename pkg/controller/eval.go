package controller

import (
	"fmt"
	"math"
)

type pidState struct {
	integ   float64
	prevErr float64
	inited  bool
}

type filterState struct {
	val    float64
	inited bool
}

// Runtime holds stateful PID integrators, low-pass filters, and rate limiters
// across consecutive real-time ticks of a compiled Program.
type Runtime struct {
	prog      *Program
	pids      map[int]*pidState
	lpfs      map[int]*filterState
	ratelims  map[int]*filterState
	vars      map[string]float64
}

// NewRuntime instantiates a stateful real-time evaluator for prog.
func NewRuntime(prog *Program) *Runtime {
	return &Runtime{
		prog:     prog,
		pids:     map[int]*pidState{},
		lpfs:     map[int]*filterState{},
		ratelims: map[int]*filterState{},
		vars:     make(map[string]float64, 32),
	}
}

// Reset clears all integrator, filter, and rate-limiter states.
func (r *Runtime) Reset() {
	clear(r.pids)
	clear(r.lpfs)
	clear(r.ratelims)
	clear(r.vars)
}

// Step executes one deterministic real-time tick of the user controller script.
func (r *Runtime) Step(in SensorFrame) (ActuatorCommand, error) {
	if r.prog == nil {
		return ActuatorCommand{}, ErrEmptyScript
	}
	dt := in.DtS
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) {
		dt = 0.0025 // 400 Hz default
	}

	v := r.vars
	clear(v)
	v["time_s"] = in.TimeS
	v["dt_s"] = dt
	v["roll_deg"] = in.RollDeg
	v["pitch_deg"] = in.PitchDeg
	v["yaw_deg"] = in.YawDeg
	v["roll_rate_dps"] = in.RollRateDPS
	v["pitch_rate_dps"] = in.PitchRateDPS
	v["yaw_rate_dps"] = in.YawRateDPS
	v["airspeed_ms"] = in.AirspeedMS
	v["aoa_deg"] = in.AoADeg
	v["beta_deg"] = in.BetaDeg
	v["alt_m"] = in.AltM
	v["battery_v"] = in.BatteryV
	v["current_a"] = in.CurrentA
	v["pitch_cmd_deg"] = in.PitchCmdDeg
	v["roll_cmd_deg"] = in.RollCmdDeg
	v["yaw_cmd_deg"] = in.YawCmdDeg
	v["throttle_cmd"] = in.ThrottleCmd
	v["flap_switch"] = in.FlapSwitch
	v["speedbrake_switch"] = in.SpeedbrakeSwitch
	v["gear_switch"] = in.GearSwitch
	v["engine_n1_pct"] = in.EngineN1Pct
	v["engine_egt_k"] = in.EngineEGTK
	v["fuel_press_bar"] = in.FuelPressBar
	v["hyd_press_bar"] = in.HydPressBar
	v["coolant_temp_c"] = in.CoolantTempC

	ops := 0
	for _, st := range r.prog.Statements {
		val, err := r.evalExpr(st.Expr, dt, &ops)
		if err != nil {
			return ActuatorCommand{}, fmt.Errorf("line %d: %w", st.Line, err)
		}
		if math.IsNaN(val) || math.IsInf(val, 0) {
			val = 0
		}
		v[st.Target] = val
	}

	return ActuatorCommand{
		FlapDeg:         v["flap_deg"],
		SlatDeg:         v["slat_deg"],
		AileronDeg:      v["aileron_deg"],
		ElevatorDeg:     v["elevator_deg"],
		RudderDeg:       v["rudder_deg"],
		SpeedbrakeDeg:   v["speedbrake_deg"],
		Throttle:        v["throttle"],
		GearDeploy:      v["gear_deploy"],
		Motor1Cmd:       v["motor1_cmd"],
		Motor2Cmd:       v["motor2_cmd"],
		GimbalPanDeg:    v["gimbal_pan_deg"],
		GimbalTiltDeg:   v["gimbal_tilt_deg"],
		FuelPumpCmd:     v["fuel_pump_cmd"],
		HydPumpCmd:      v["hyd_pump_cmd"],
		CoolantPumpCmd:  v["coolant_pump_cmd"],
		FuelShutoffOpen: v["fuel_shutoff_open"],
		BleedValveCmd:   v["bleed_valve_cmd"],
		TVCPitchDeg:     v["tvc_pitch_deg"],
		TVCYawDeg:       v["tvc_yaw_deg"],
	}, nil
}

func (r *Runtime) evalExpr(e expr, dt float64, ops *int) (float64, error) {
	*ops++
	if *ops > MaxOpsPerTick {
		return 0, ErrOpBudget
	}

	switch n := e.(type) {
	case numLit:
		return n.Val, nil
	case identExpr:
		return r.vars[n.Name], nil
	case unaryExpr:
		val, err := r.evalExpr(n.X, dt, ops)
		if err != nil {
			return 0, err
		}
		if n.Op == "-" {
			return -val, nil
		}
		return val, nil
	case binExpr:
		l, err := r.evalExpr(n.L, dt, ops)
		if err != nil {
			return 0, err
		}
		rv, err := r.evalExpr(n.R, dt, ops)
		if err != nil {
			return 0, err
		}
		switch n.Op {
		case "+":
			return l + rv, nil
		case "-":
			return l - rv, nil
		case "*":
			return l * rv, nil
		case "/":
			if math.Abs(rv) < 1e-12 {
				return 0, nil
			}
			return l / rv, nil
		case "<":
			return boolFloat(l < rv), nil
		case ">":
			return boolFloat(l > rv), nil
		case "<=":
			return boolFloat(l <= rv), nil
		case ">=":
			return boolFloat(l >= rv), nil
		case "==":
			return boolFloat(math.Abs(l-rv) < 1e-9), nil
		default:
			return 0, fmt.Errorf("%w: unknown operator %q", ErrSyntax, n.Op)
		}
	case callExpr:
		args := make([]float64, len(n.Args))
		for i, a := range n.Args {
			v, err := r.evalExpr(a, dt, ops)
			if err != nil {
				return 0, err
			}
			args[i] = v
		}
		return r.evalBuiltin(n.Name, args, dt)
	default:
		return 0, fmt.Errorf("%w: unsupported expression", ErrSyntax)
	}
}

func (r *Runtime) evalBuiltin(name string, args []float64, dt float64) (float64, error) {
	switch name {
	case "clamp":
		if len(args) != 3 {
			return 0, fmt.Errorf("%w: clamp(x, lo, hi) requires 3 args", ErrSyntax)
		}
		return math.Max(args[1], math.Min(args[2], args[0])), nil
	case "min":
		if len(args) != 2 {
			return 0, fmt.Errorf("%w: min(a, b) requires 2 args", ErrSyntax)
		}
		return math.Min(args[0], args[1]), nil
	case "max":
		if len(args) != 2 {
			return 0, fmt.Errorf("%w: max(a, b) requires 2 args", ErrSyntax)
		}
		return math.Max(args[0], args[1]), nil
	case "abs":
		if len(args) != 1 {
			return 0, fmt.Errorf("%w: abs(x) requires 1 arg", ErrSyntax)
		}
		return math.Abs(args[0]), nil
	case "sin":
		if len(args) != 1 {
			return 0, fmt.Errorf("%w: sin(x) requires 1 arg", ErrSyntax)
		}
		return math.Sin(args[0]), nil
	case "cos":
		if len(args) != 1 {
			return 0, fmt.Errorf("%w: cos(x) requires 1 arg", ErrSyntax)
		}
		return math.Cos(args[0]), nil
	case "sqrt":
		if len(args) != 1 {
			return 0, fmt.Errorf("%w: sqrt(x) requires 1 arg", ErrSyntax)
		}
		if args[0] <= 0 {
			return 0, nil
		}
		return math.Sqrt(args[0]), nil
	case "sign":
		if len(args) != 1 {
			return 0, fmt.Errorf("%w: sign(x) requires 1 arg", ErrSyntax)
		}
		if args[0] > 0 {
			return 1, nil
		}
		if args[0] < 0 {
			return -1, nil
		}
		return 0, nil
	case "deadband":
		if len(args) != 2 {
			return 0, fmt.Errorf("%w: deadband(x, band) requires 2 args", ErrSyntax)
		}
		if math.Abs(args[0]) <= math.Abs(args[1]) {
			return 0, nil
		}
		return args[0], nil
	case "if_then":
		if len(args) != 3 {
			return 0, fmt.Errorf("%w: if_then(cond, a, b) requires 3 args", ErrSyntax)
		}
		if args[0] != 0 {
			return args[1], nil
		}
		return args[2], nil
	case "pid":
		if len(args) != 5 {
			return 0, fmt.Errorf("%w: pid(ch, err, kp, ki, kd) requires 5 args", ErrSyntax)
		}
		ch := int(math.Round(args[0]))
		errVal, kp, ki, kd := args[1], args[2], args[3], args[4]
		st, ok := r.pids[ch]
		if !ok {
			st = &pidState{}
			r.pids[ch] = st
		}
		st.integ = math.Max(-40.0, math.Min(40.0, st.integ+errVal*dt))
		deriv := 0.0
		if st.inited {
			deriv = (errVal - st.prevErr) / dt
		}
		st.prevErr = errVal
		st.inited = true
		return kp*errVal + ki*st.integ + kd*deriv, nil
	case "lpf":
		if len(args) != 3 {
			return 0, fmt.Errorf("%w: lpf(ch, x, tau_s) requires 3 args", ErrSyntax)
		}
		ch := int(math.Round(args[0]))
		x, tau := args[1], math.Max(args[2], 1e-4)
		st, ok := r.lpfs[ch]
		if !ok {
			st = &filterState{val: x, inited: true}
			r.lpfs[ch] = st
			return x, nil
		}
		alpha := dt / (tau + dt)
		st.val += alpha * (x - st.val)
		return st.val, nil
	case "ratelimit":
		if len(args) != 3 {
			return 0, fmt.Errorf("%w: ratelimit(ch, target, max_rate) requires 3 args", ErrSyntax)
		}
		ch := int(math.Round(args[0]))
		target, maxRate := args[1], math.Max(args[2], 1e-3)
		st, ok := r.ratelims[ch]
		if !ok {
			st = &filterState{val: target, inited: true}
			r.ratelims[ch] = st
			return target, nil
		}
		step := math.Max(-maxRate*dt, math.Min(maxRate*dt, target-st.val))
		st.val += step
		return st.val, nil
	default:
		return 0, fmt.Errorf("%w: unknown builtin %q", ErrSyntax, name)
	}
}

func boolFloat(b bool) float64 {
	if b {
		return 1.0
	}
	return 0.0
}
