// Package controller implements gongjang-core's sandboxed, deterministic
// real-time programmable controller script engine (200-1000 Hz), Iron-Bird
// coupled electromechanical/PCB bench runner, and standalone C99 firmware exporter.
package controller

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	MaxScriptBytes = 64 * 1024
	MaxStatements  = 512
	MaxOpsPerTick  = 4096
)

var (
	ErrSyntax      = errors.New("controller: syntax error")
	ErrOpBudget    = errors.New("controller: tick operation budget exceeded")
	ErrEmptyScript = errors.New("controller: empty script")
)

// SensorFrame captures one real-time tick of simulated or hardware sensor inputs.
type SensorFrame struct {
	TimeS            float64 `json:"time_s"`
	DtS              float64 `json:"dt_s"`
	RollDeg          float64 `json:"roll_deg"`
	PitchDeg         float64 `json:"pitch_deg"`
	YawDeg           float64 `json:"yaw_deg"`
	RollRateDPS      float64 `json:"roll_rate_dps"`
	PitchRateDPS     float64 `json:"pitch_rate_dps"`
	YawRateDPS       float64 `json:"yaw_rate_dps"`
	AirspeedMS       float64 `json:"airspeed_ms"`
	AoADeg           float64 `json:"aoa_deg"`
	BetaDeg          float64 `json:"beta_deg"`
	AltM             float64 `json:"alt_m"`
	BatteryV         float64 `json:"battery_v"`
	CurrentA         float64 `json:"current_a"`
	PitchCmdDeg      float64 `json:"pitch_cmd_deg"`
	RollCmdDeg       float64 `json:"roll_cmd_deg"`
	YawCmdDeg        float64 `json:"yaw_cmd_deg"`
	ThrottleCmd      float64 `json:"throttle_cmd"`
	FlapSwitch       float64 `json:"flap_switch"`       // 0..1
	SpeedbrakeSwitch float64 `json:"speedbrake_switch"` // 0..1
	GearSwitch       float64 `json:"gear_switch"`       // 0..1
	EngineN1Pct      float64 `json:"engine_n1_pct"`     // 0..110 %RPM
	EngineEGTK       float64 `json:"engine_egt_k"`      // K
	FuelPressBar     float64 `json:"fuel_press_bar"`    // bar
	HydPressBar      float64 `json:"hyd_press_bar"`     // bar
	CoolantTempC     float64 `json:"coolant_temp_c"`    // deg C
}

// ActuatorCommand captures all aerodynamic & electromechanical outputs of one tick.
type ActuatorCommand struct {
	FlapDeg         float64 `json:"flap_deg"`
	SlatDeg         float64 `json:"slat_deg"`
	AileronDeg      float64 `json:"aileron_deg"`
	ElevatorDeg     float64 `json:"elevator_deg"`
	RudderDeg       float64 `json:"rudder_deg"`
	SpeedbrakeDeg   float64 `json:"speedbrake_deg"`
	Throttle        float64 `json:"throttle"`
	GearDeploy      float64 `json:"gear_deploy"`
	Motor1Cmd       float64 `json:"motor1_cmd"`
	Motor2Cmd       float64 `json:"motor2_cmd"`
	GimbalPanDeg    float64 `json:"gimbal_pan_deg"`
	GimbalTiltDeg   float64 `json:"gimbal_tilt_deg"`
	FuelPumpCmd     float64 `json:"fuel_pump_cmd"`     // 0..1
	HydPumpCmd      float64 `json:"hyd_pump_cmd"`      // 0..1
	CoolantPumpCmd  float64 `json:"coolant_pump_cmd"`  // 0..1
	FuelShutoffOpen float64 `json:"fuel_shutoff_open"` // 0 or 1
	BleedValveCmd   float64 `json:"bleed_valve_cmd"`   // 0..1
	TVCPitchDeg     float64 `json:"tvc_pitch_deg"`     // deg
	TVCYawDeg       float64 `json:"tvc_yaw_deg"`       // deg
}

// DefaultControlScript returns a clean, production-grade FBW control law script
// with PID attitude/rate damping, AoA maneuver-flap scheduling, and speedbrake control.
func DefaultControlScript() string {
	return `# Nullpunkt / Aperture Real-Time Flight & Actuator Control Law (400 Hz)
let pitch_err = pitch_cmd_deg - pitch_deg
let roll_err  = roll_cmd_deg - roll_deg
let yaw_err   = yaw_cmd_deg - yaw_rate_dps * 0.35

elevator_deg   = clamp(pid(1, pitch_err, 0.90, 0.14, 0.22) - 0.18 * pitch_rate_dps, -25, 25)
aileron_deg    = clamp(pid(2, roll_err,  0.80, 0.10, 0.16) - 0.14 * roll_rate_dps,  -28, 28)
rudder_deg     = clamp(pid(3, yaw_err,   0.60, 0.06, 0.12), -26, 26)
flap_deg       = clamp(flap_switch * 32.0 + lpf(1, max(0, aoa_deg - 10.0) * 1.4, 0.20), -10, 35)
slat_deg       = clamp(flap_deg * 0.68, 0, 24)
speedbrake_deg = clamp(ratelimit(1, speedbrake_switch * 52.0, 90.0), 0, 55)
throttle       = clamp(throttle_cmd, 0, 1)
motor1_cmd     = throttle
motor2_cmd     = throttle
gear_deploy    = clamp(gear_switch, 0, 1)
`
}

// Program is a compiled, immutable AST of a user controller script.
type Program struct {
	Source     string
	Statements []stmt
}

type stmt struct {
	IsLet  bool
	Target string
	Expr   expr
	Line   int
}

type expr interface {
	exprNode()
}

type numLit struct{ Val float64 }
type identExpr struct{ Name string }
type unaryExpr struct {
	Op string
	X  expr
}
type binExpr struct {
	Op   string
	L, R expr
}
type callExpr struct {
	Name string
	Args []expr
}

func (numLit) exprNode()    {}
func (identExpr) exprNode() {}
func (unaryExpr) exprNode() {}
func (binExpr) exprNode()   {}
func (callExpr) exprNode()  {}

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokNum
	tokIdent
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokLParen
	tokRParen
	tokComma
	tokLT
	tokGT
	tokLE
	tokGE
	tokEQ
)

type token struct {
	kind tokenKind
	text string
	num  float64
}

func lexExpr(src string) ([]token, error) {
	out := make([]token, 0, 16)
	i := 0
	for i < len(src) {
		ch := src[i]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			i++
			continue
		}
		if (ch >= '0' && ch <= '9') || (ch == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9') {
			start := i
			for i < len(src) && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.') {
				i++
			}
			v, err := strconv.ParseFloat(src[start:i], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("%w: invalid number %q", ErrSyntax, src[start:i])
			}
			out = append(out, token{kind: tokNum, text: src[start:i], num: v})
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
			start := i
			for i < len(src) && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || (src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
				i++
			}
			out = append(out, token{kind: tokIdent, text: src[start:i]})
			continue
		}
		switch ch {
		case '+':
			out = append(out, token{kind: tokPlus, text: "+"})
			i++
		case '-':
			out = append(out, token{kind: tokMinus, text: "-"})
			i++
		case '*':
			out = append(out, token{kind: tokStar, text: "*"})
			i++
		case '/':
			out = append(out, token{kind: tokSlash, text: "/"})
			i++
		case '(':
			out = append(out, token{kind: tokLParen, text: "("})
			i++
		case ')':
			out = append(out, token{kind: tokRParen, text: ")"})
			i++
		case ',':
			out = append(out, token{kind: tokComma, text: ","})
			i++
		case '<':
			if i+1 < len(src) && src[i+1] == '=' {
				out = append(out, token{kind: tokLE, text: "<="})
				i += 2
			} else {
				out = append(out, token{kind: tokLT, text: "<"})
				i++
			}
		case '>':
			if i+1 < len(src) && src[i+1] == '=' {
				out = append(out, token{kind: tokGE, text: ">="})
				i += 2
			} else {
				out = append(out, token{kind: tokGT, text: ">"})
				i++
			}
		case '=':
			if i+1 < len(src) && src[i+1] == '=' {
				out = append(out, token{kind: tokEQ, text: "=="})
				i += 2
			} else {
				return nil, fmt.Errorf("%w: unexpected '=' in expression", ErrSyntax)
			}
		default:
			return nil, fmt.Errorf("%w: unexpected character %q", ErrSyntax, ch)
		}
	}
	out = append(out, token{kind: tokEOF})
	return out, nil
}

type parser struct {
	toks []token
	pos  int
}

func (p *parser) peek() token {
	if p.pos >= len(p.toks) {
		return token{kind: tokEOF}
	}
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

func (p *parser) parseComparison() (expr, error) {
	left, err := p.parseAddSub()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokLT && t.kind != tokGT && t.kind != tokLE && t.kind != tokGE && t.kind != tokEQ {
			return left, nil
		}
		p.next()
		right, err := p.parseAddSub()
		if err != nil {
			return nil, err
		}
		left = binExpr{Op: t.text, L: left, R: right}
	}
}

func (p *parser) parseAddSub() (expr, error) {
	left, err := p.parseMulDiv()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokPlus && t.kind != tokMinus {
			return left, nil
		}
		p.next()
		right, err := p.parseMulDiv()
		if err != nil {
			return nil, err
		}
		left = binExpr{Op: t.text, L: left, R: right}
	}
}

func (p *parser) parseMulDiv() (expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokStar && t.kind != tokSlash {
			return left, nil
		}
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = binExpr{Op: t.text, L: left, R: right}
	}
}

func (p *parser) parseUnary() (expr, error) {
	t := p.peek()
	if t.kind == tokMinus || t.kind == tokPlus {
		p.next()
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return unaryExpr{Op: t.text, X: x}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (expr, error) {
	t := p.next()
	switch t.kind {
	case tokNum:
		return numLit{Val: t.num}, nil
	case tokIdent:
		if p.peek().kind == tokLParen {
			p.next() // '('
			args := []expr{}
			if p.peek().kind != tokRParen {
				for {
					arg, err := p.parseComparison()
					if err != nil {
						return nil, err
					}
					args = append(args, arg)
					if p.peek().kind != tokComma {
						break
					}
					p.next()
				}
			}
			if p.next().kind != tokRParen {
				return nil, fmt.Errorf("%w: expected ')' after call %s", ErrSyntax, t.text)
			}
			return callExpr{Name: strings.ToLower(t.text), Args: args}, nil
		}
		return identExpr{Name: strings.ToLower(t.text)}, nil
	case tokLParen:
		inner, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		if p.next().kind != tokRParen {
			return nil, fmt.Errorf("%w: expected ')'", ErrSyntax)
		}
		return inner, nil
	default:
		return nil, fmt.Errorf("%w: unexpected token %q", ErrSyntax, t.text)
	}
}

// Compile parses and validates a user controller script into an immutable Program.
func Compile(source string) (*Program, error) {
	if len(source) > MaxScriptBytes {
		return nil, fmt.Errorf("%w: script exceeds %d bytes", ErrSyntax, MaxScriptBytes)
	}
	lines := strings.Split(source, "\n")
	stmts := make([]stmt, 0, len(lines))

	for idx, raw := range lines {
		lineNo := idx + 1
		if cIdx := strings.IndexByte(raw, '#'); cIdx >= 0 {
			raw = raw[:cIdx]
		}
		if cIdx := strings.Index(raw, "//"); cIdx >= 0 {
			raw = raw[:cIdx]
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if len(stmts) >= MaxStatements {
			return nil, fmt.Errorf("%w: exceeds %d statements", ErrSyntax, MaxStatements)
		}

		isLet := false
		if strings.HasPrefix(line, "let ") {
			isLet = true
			line = strings.TrimSpace(strings.TrimPrefix(line, "let "))
		}
		eqIdx := strings.IndexByte(line, '=')
		if eqIdx <= 0 {
			return nil, fmt.Errorf("%w: line %d: expected assignment", ErrSyntax, lineNo)
		}
		target := strings.ToLower(strings.TrimSpace(line[:eqIdx]))
		if !isValidIdent(target) {
			return nil, fmt.Errorf("%w: line %d: invalid identifier %q", ErrSyntax, lineNo, target)
		}
		rhs := strings.TrimSpace(line[eqIdx+1:])
		toks, err := lexExpr(rhs)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		p := &parser{toks: toks}
		ex, err := p.parseComparison()
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		if p.peek().kind != tokEOF {
			return nil, fmt.Errorf("%w: line %d: trailing token %q", ErrSyntax, lineNo, p.peek().text)
		}
		stmts = append(stmts, stmt{
			IsLet:  isLet,
			Target: target,
			Expr:   ex,
			Line:   lineNo,
		})
	}

	if len(stmts) == 0 {
		return nil, ErrEmptyScript
	}
	return &Program{Source: source, Statements: stmts}, nil
}

func isValidIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if i == 0 && !(ch == '_' || (ch >= 'a' && ch <= 'z')) {
			return false
		}
		if !(ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
			return false
		}
	}
	return true
}
