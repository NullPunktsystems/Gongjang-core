package aero

import (
	"context"
	"errors"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

type statusOut struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Architecture string   `json:"architecture"`
	ParamCount   int      `json:"param_count"`
	Tasks        []string `json:"tasks"`
	Policies     []string `json:"policies"`
	Intents      []string `json:"intents"`
}

type predictIn struct {
	TaskID string    `json:"task_id" desc:"Aero task identifier"`
	X      []float64 `json:"x" desc:"Input feature vector"`
}

type predictOut struct {
	Mean         []float64 `json:"mean"`
	EpistemicStd []float64 `json:"epistemic_std"`
	AleatoricStd []float64 `json:"aleatoric_std"`
	TotalStd     []float64 `json:"total_std"`
}

type gradIn struct {
	TaskID    string    `json:"task_id" desc:"Aero task identifier"`
	X         []float64 `json:"x" desc:"Input feature vector"`
	DLossDOut []float64 `json:"d_loss_d_out" desc:"Output sensitivity weights"`
}

type gradOut struct {
	Prediction predictOut `json:"prediction"`
	GradX      []float64  `json:"grad_x"`
}

type decideIn struct {
	PolicyID  string    `json:"policy_id" desc:"Aero policy identifier"`
	State     []float64 `json:"state" desc:"Observed state vector"`
	Goal      []float64 `json:"goal" desc:"Target goal vector"`
	AllowMask []bool    `json:"allow_mask,omitempty" desc:"Optional boolean allow mask per policy tool"`
}

type decideOut struct {
	ToolIndex    int       `json:"tool_index"`
	ToolName     string    `json:"tool_name"`
	Confidence   float64   `json:"confidence"`
	Entropy      float64   `json:"entropy"`
	Disagreement float64   `json:"disagreement"`
	OODRatio     float64   `json:"ood_ratio"`
	Abstained    bool      `json:"abstained"`
	Probs        []float64 `json:"probs"`
	ArgMean      []float64 `json:"arg_mean"`
	ArgStd       []float64 `json:"arg_std"`
}

type intentIn struct {
	IntentID string `json:"intent_id" desc:"Aero intent encoder identifier"`
	Prompt   string `json:"prompt" desc:"Natural-language engineering prompt"`
}

type intentOut struct {
	IntentID     string        `json:"intent_id"`
	PolicyID     string        `json:"policy_id"`
	Confidence   float64       `json:"confidence"`
	Disagreement float64       `json:"disagreement"`
	OODRatio     float64       `json:"ood_ratio"`
	Abstained    bool          `json:"abstained"`
	GoalMean     []float64     `json:"goal_mean"`
	GoalStd      []float64     `json:"goal_std"`
	ActiveProb   []float64     `json:"active_prob"`
	Bounds       []BoundTarget `json:"bounds,omitempty"`
	EncodeUS     float64       `json:"encode_us"`
	ParseUS      float64       `json:"parse_us"`
}

// RegisterAeroTools registers read-only aero.status, aero.predict, aero.grad,
// aero.decide, and aero.intent tools directly into reg so both JS and JS-free
// callers can invoke Aero.
func RegisterAeroTools(reg *codemode.Registry, model *neural.AeroModel) error {
	if reg == nil {
		return errors.New("codemode/aero: nil registry")
	}
	if model == nil {
		return errors.New("codemode/aero: nil aero model")
	}

	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "aero.status",
		Category:    "aero",
		Summary:     "Return loaded Aero model metadata, tasks, and policies",
		Description: "Return loaded Aero checkpoint version, parameter count, task IDs, and policy IDs.",
		ReadOnly:    true,
	}, func(_ context.Context, _ struct{}) (statusOut, error) {
		tasks := model.TaskIDs()
		if tasks == nil {
			tasks = []string{}
		}
		policies := model.PolicyIDs()
		if policies == nil {
			policies = []string{}
		}
		intents := model.IntentIDs()
		if intents == nil {
			intents = []string{}
		}
		return statusOut{
			Name:         model.Checkpoint.Name,
			Version:      model.Checkpoint.Version,
			Architecture: model.Checkpoint.Architecture,
			ParamCount:   model.ParamCount(),
			Tasks:        tasks,
			Policies:     policies,
			Intents:      intents,
		}, nil
	}); err != nil {
		return err
	}

	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "aero.predict",
		Category:    "aero",
		Summary:     "Run pure-Go Aero ensemble prediction for a task",
		Description: "Run forward inference on an Aero task and return mean and uncertainty vectors.",
		ReadOnly:    true,
	}, func(_ context.Context, in predictIn) (predictOut, error) {
		pred, err := model.Predict(in.TaskID, in.X)
		if err != nil {
			return predictOut{}, err
		}
		return predictOut{
			Mean:         pred.Mean,
			EpistemicStd: pred.EpistemicStd,
			AleatoricStd: pred.AleatoricStd,
			TotalStd:     pred.TotalStd,
		}, nil
	}); err != nil {
		return err
	}

	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "aero.grad",
		Category:    "aero",
		Summary:     "Compute analytical Aero input gradients for a task",
		Description: "Compute forward prediction and exact analytical scalar gradient dL/dx for an Aero task.",
		ReadOnly:    true,
	}, func(_ context.Context, in gradIn) (gradOut, error) {
		pred, gradX, err := model.ScalarGrad(in.TaskID, in.X, in.DLossDOut)
		if err != nil {
			return gradOut{}, err
		}
		return gradOut{
			Prediction: predictOut{
				Mean:         pred.Mean,
				EpistemicStd: pred.EpistemicStd,
				AleatoricStd: pred.AleatoricStd,
				TotalStd:     pred.TotalStd,
			},
			GradX: gradX,
		}, nil
	}); err != nil {
		return err
	}

	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "aero.decide",
		Category:    "aero",
		Summary:     "Select a masked tool and arguments using an Aero policy",
		Description: "Run masked tool routing and FiLM argument prediction for a policy ID.",
		ReadOnly:    true,
	}, func(_ context.Context, in decideIn) (decideOut, error) {
		var dec neural.AeroToolDecision
		if err := model.SelectToolInto(in.PolicyID, in.State, in.Goal, in.AllowMask, &dec); err != nil {
			return decideOut{}, err
		}
		return decideOut{
			ToolIndex:    dec.ToolIndex,
			ToolName:     dec.ToolName,
			Confidence:   dec.Confidence,
			Entropy:      dec.Entropy,
			Disagreement: dec.Disagreement,
			OODRatio:     dec.OODRatio,
			Abstained:    dec.Abstained,
			Probs:        dec.Probs,
			ArgMean:      dec.ArgMean,
			ArgStd:       dec.ArgStd,
		}, nil
	}); err != nil {
		return err
	}

	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "aero.intent",
		Category:    "aero",
		Summary:     "Encode a natural-language engineering prompt into a structured goal vector",
		Description: "Run pure-Go Aero intent encoding, deterministic unit/comparator parsing, and unit-to-goal binding.",
		ReadOnly:    true,
	}, func(_ context.Context, in intentIn) (intentOut, error) {
		spec, ok := model.IntentSpec(in.IntentID)
		if !ok {
			return intentOut{}, neural.ErrAeroUnknownIntent
		}
		var dec neural.AeroIntentDecision
		encStart := time.Now()
		if err := model.EncodeIntentInto(in.IntentID, in.Prompt, &dec); err != nil {
			return intentOut{}, err
		}
		encUS := elapsedUS(encStart)

		parseStart := time.Now()
		parsed := ParseConstraints(in.Prompt)
		var bounds []BoundTarget
		if !dec.Abstained {
			bounds = ApplyUnitBindingsWithPrompt(in.Prompt, spec, &dec, parsed)
		}
		parseUS := elapsedUS(parseStart)

		return intentOut{
			IntentID:     dec.IntentID,
			PolicyID:     dec.PolicyID,
			Confidence:   dec.Confidence,
			Disagreement: dec.Disagreement,
			OODRatio:     dec.OODRatio,
			Abstained:    dec.Abstained,
			GoalMean:     dec.GoalMean,
			GoalStd:      dec.GoalStd,
			ActiveProb:   dec.ActiveProb,
			Bounds:       bounds,
			EncodeUS:     encUS,
			ParseUS:      parseUS,
		}, nil
	}); err != nil {
		return err
	}

	return nil
}
