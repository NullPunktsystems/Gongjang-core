package controller

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
)

// BenchSample captures one decimated oscilloscope telemetry point from Iron-Bird bench testing.
type BenchSample struct {
	TimeS        float64 `json:"time_s"`
	PitchCmdDeg  float64 `json:"pitch_cmd_deg"`
	PitchDeg     float64 `json:"pitch_deg"`
	RollCmdDeg   float64 `json:"roll_cmd_deg"`
	RollDeg      float64 `json:"roll_deg"`
	ElevatorDeg  float64 `json:"elevator_deg"`
	AileronDeg   float64 `json:"aileron_deg"`
	FlapDeg      float64 `json:"flap_deg"`
	RudderDeg    float64 `json:"rudder_deg"`
	BusVoltV     float64 `json:"bus_volt_v"`
	TotalCurrA   float64 `json:"total_curr_a"`
	PeakBoardC   float64 `json:"peak_board_c"`
}

// BenchReport summarizes an Iron-Bird coupled controller + actuator + .np-board test run.
type BenchReport struct {
	Scenario         string        `json:"scenario"`
	RateHz           int           `json:"rate_hz"`
	DurationS        float64       `json:"duration_s"`
	TicksExecuted    int           `json:"ticks_executed"`
	PeakCurrentA     float64       `json:"peak_current_a"`
	MinBusVoltV      float64       `json:"min_bus_volt_v"`
	PeakBoardTempC   float64       `json:"peak_board_temp_c"`
	BrownoutDetected bool          `json:"brownout_detected"`
	ThermalFault     bool          `json:"thermal_fault"`
	FinalPitchErrDeg float64       `json:"final_pitch_err_deg"`
	FinalRollErrDeg  float64       `json:"final_roll_err_deg"`
	Pass             bool          `json:"pass"`
	Alerts           []string      `json:"alerts"`
	Trace            []BenchSample `json:"trace"`
}

// RunIronBirdBench runs prog in a closed-loop Iron-Bird hardware-in-the-loop
// simulation coupled with physical KinematicJoint actuators and a .np-board
// electrical/thermal model.
func RunIronBirdBench(
	prog *Program,
	board *mechatronics.BoardPackage,
	scenario string,
	durationS float64,
	rateHz int,
) (*BenchReport, error) {
	if prog == nil {
		return nil, ErrEmptyScript
	}
	if durationS <= 0 {
		durationS = 4.0
	}
	if rateHz < 50 {
		rateHz = 200
	}
	if rateHz > 1000 {
		rateHz = 1000
	}
	if scenario == "" {
		scenario = "multi_axis_check"
	}

	b := mechatronics.DefaultFlightControllerBoard()
	if board != nil {
		b = *board
	}

	// Coupled physical actuators (elevators, ailerons, flaps, ruddervators).
	elevEHA := mechatronics.KinematicJoint{
		ID: "elev_eha", Kind: mechatronics.JointHingeActuator,
		MinLimit: -25, MaxLimit: 25, MaxSlewRate: 90, StallTorqueNm: 180,
		NominalVoltV: 28, NoLoadCurrentA: 0.4, PeakCurrentA: 9.0,
	}
	ailEHA := mechatronics.KinematicJoint{
		ID: "ail_eha", Kind: mechatronics.JointHingeActuator,
		MinLimit: -28, MaxLimit: 28, MaxSlewRate: 110, StallTorqueNm: 140,
		NominalVoltV: 28, NoLoadCurrentA: 0.35, PeakCurrentA: 7.5,
	}
	flapEHA := mechatronics.KinematicJoint{
		ID: "flap_eha", Kind: mechatronics.JointHingeActuator,
		MinLimit: -10, MaxLimit: 35, MaxSlewRate: 45, StallTorqueNm: 220,
		NominalVoltV: 28, NoLoadCurrentA: 0.3, PeakCurrentA: 11.0,
	}
	rudEHA := mechatronics.KinematicJoint{
		ID: "rud_eha", Kind: mechatronics.JointHingeActuator,
		MinLimit: -26, MaxLimit: 26, MaxSlewRate: 95, StallTorqueNm: 130,
		NominalVoltV: 28, NoLoadCurrentA: 0.3, PeakCurrentA: 7.0,
	}

	rt := NewRuntime(prog)
	dt := 1.0 / float64(rateHz)
	ticks := int(math.Round(durationS * float64(rateHz)))
	stride := max(ticks/120, 1)

	rep := &BenchReport{
		Scenario:    scenario,
		RateHz:      rateHz,
		DurationS:   durationS,
		MinBusVoltV: 999.0,
		Alerts:      []string{},
		Trace:       make([]BenchSample, 0, 128),
	}

	var pitchDeg, pitchRate, rollDeg, rollRate, yawRate float64
	alertSeen := map[string]bool{}
	var lastPitchCmd, lastRollCmd float64

	for k := 0; k < ticks; k++ {
		t := float64(k) * dt
		pitchCmd, rollCmd, yawCmd, flapSw, sbSw := evalBenchScenario(scenario, t)
		lastPitchCmd, lastRollCmd = pitchCmd, rollCmd

		in := SensorFrame{
			TimeS:            t,
			DtS:              dt,
			RollDeg:          rollDeg,
			PitchDeg:         pitchDeg,
			RollRateDPS:      rollRate,
			PitchRateDPS:     pitchRate,
			YawRateDPS:       yawRate,
			AirspeedMS:       145.0,
			AoADeg:           4.0 + 0.35*pitchDeg,
			AltM:             3000.0,
			BatteryV:         28.0,
			PitchCmdDeg:      pitchCmd,
			RollCmdDeg:       rollCmd,
			YawCmdDeg:        yawCmd,
			ThrottleCmd:      0.72,
			FlapSwitch:       flapSw,
			SpeedbrakeSwitch: sbSw,
		}

		cmd, err := rt.Step(in)
		if err != nil {
			return nil, err
		}

		// Step physical actuators under aerodynamic hinge moments.
		elevEHA.Step(dt, cmd.ElevatorDeg, math.Abs(elevEHA.Position)*2.4)
		ailEHA.Step(dt, cmd.AileronDeg, math.Abs(ailEHA.Position)*1.8)
		flapEHA.Step(dt, cmd.FlapDeg, math.Abs(flapEHA.Position)*3.1)
		rudEHA.Step(dt, cmd.RudderDeg, math.Abs(rudEHA.Position)*1.5)

		// Second-order representative airframe pitch/roll/yaw rotational plant.
		pitchAcc := 16.0*elevEHA.Position - 3.6*pitchRate - 1.2*pitchDeg
		rollAcc := 22.0*ailEHA.Position - 4.4*rollRate
		yawAcc := 12.0*rudEHA.Position - 3.2*yawRate
		pitchRate += pitchAcc * dt
		pitchDeg += pitchRate * dt
		rollRate += rollAcc * dt
		rollDeg += rollRate * dt
		yawRate += yawAcc * dt

		// Coupled .np-board electrical & thermal step.
		totalCurr := elevEHA.CurrentA + ailEHA.CurrentA + flapEHA.CurrentA + rudEHA.CurrentA
		if scenario == "brownout_stress" && t >= 1.5 && t <= 2.5 {
			totalCurr += 65.0 // Simulated shorted actuator overload
		}
		elec := b.EvaluateElectricalStep(32.0, dt, map[string]float64{
			"28V_MAIN":     totalCurr,
			"5V_SERVO_BEC": 2.4 + 0.12*totalCurr,
			"3V3_MCU":      0.65,
		})

		busV := elec.RailVoltagesV["28V_MAIN"]
		peakC := 32.0
		for _, tc := range elec.NodeTempsC {
			if tc > peakC {
				peakC = tc
			}
		}
		if totalCurr > rep.PeakCurrentA {
			rep.PeakCurrentA = totalCurr
		}
		if busV < rep.MinBusVoltV {
			rep.MinBusVoltV = busV
		}
		if peakC > rep.PeakBoardTempC {
			rep.PeakBoardTempC = peakC
		}
		if elec.Brownout {
			rep.BrownoutDetected = true
		}
		if elec.ThermalFault {
			rep.ThermalFault = true
		}
		for _, a := range elec.Alerts {
			if !alertSeen[a] {
				alertSeen[a] = true
				rep.Alerts = append(rep.Alerts, a)
			}
		}

		if k%stride == 0 || k == ticks-1 {
			rep.Trace = append(rep.Trace, BenchSample{
				TimeS:       t,
				PitchCmdDeg: pitchCmd,
				PitchDeg:    pitchDeg,
				RollCmdDeg:  rollCmd,
				RollDeg:     rollDeg,
				ElevatorDeg: elevEHA.Position,
				AileronDeg:  ailEHA.Position,
				FlapDeg:     flapEHA.Position,
				RudderDeg:   rudEHA.Position,
				BusVoltV:    busV,
				TotalCurrA:  totalCurr,
				PeakBoardC:  peakC,
			})
		}
	}

	rep.TicksExecuted = ticks
	rep.FinalPitchErrDeg = math.Abs(lastPitchCmd - pitchDeg)
	rep.FinalRollErrDeg = math.Abs(lastRollCmd - rollDeg)
	rep.Pass = !rep.BrownoutDetected && !rep.ThermalFault &&
		math.Abs(pitchDeg) < 80.0 && math.Abs(rollDeg) < 120.0 &&
		rep.FinalPitchErrDeg < 5.0 && rep.FinalRollErrDeg < 5.0
	return rep, nil
}

func evalBenchScenario(scenario string, t float64) (pitchCmd, rollCmd, yawCmd, flapSw, sbSw float64) {
	switch scenario {
	case "step_pitch":
		if t >= 0.4 {
			pitchCmd = 10.0
		}
	case "step_roll":
		if t >= 0.4 {
			rollCmd = 20.0
		}
	case "flap_sweep":
		if t >= 0.3 && t <= 2.5 {
			flapSw = 1.0
		}
		if t >= 1.2 && t <= 3.0 {
			sbSw = 1.0
		}
	default: // multi_axis_check / brownout_stress
		if t >= 0.3 && t < 2.2 {
			pitchCmd = 8.0
		}
		if t >= 0.6 && t < 2.6 {
			rollCmd = 15.0
		}
		if t >= 1.0 && t < 3.0 {
			flapSw = 0.75
		}
		if t >= 1.5 && t < 2.8 {
			sbSw = 0.8
		}
	}
	return pitchCmd, rollCmd, yawCmd, flapSw, sbSw
}
