package safety_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safety"
)

func TestFTATriplexFBWExactAnalyticalAccuracy(t *testing.T) {
	t.Parallel()

	tree := safety.DefaultTriplexFBWTree()
	res, err := safety.EvaluateFTA(tree, safety.SeverityCatastrophic)
	if err != nil {
		t.Fatalf("EvaluateFTA: %v", err)
	}

	p1 := 1e-12
	p2 := 2e-11
	want := p1 + p2 - p1*p2

	if math.Abs(res.ExactTopProbPerFH-want) > 1e-18 {
		t.Fatalf("FTA exact probability error: got %.16e want %.16e", res.ExactTopProbPerFH, want)
	}
	if !res.Pass || res.SinglePointFailure || res.RequiredDAL != safety.DALA {
		t.Fatalf("expected catastrophic triplex PASS DAL-A without SPF, got %+v", res)
	}
	if len(res.MinimalCutSets) != 2 {
		t.Fatalf("expected 2 minimal cut sets of order 3, got %d", len(res.MinimalCutSets))
	}
}

func TestFTASinglePointFailureRejectedAnd2of3Voting(t *testing.T) {
	t.Parallel()

	spfTree := &safety.FTANode{
		ID:   "TOP_SPF",
		Kind: safety.GateOR,
		Children: []*safety.FTANode{
			{ID: "SINGLE_BOLT", Kind: safety.GateBasic, Probability: 5e-10},
		},
	}
	resSPF, err := safety.EvaluateFTA(spfTree, safety.SeverityCatastrophic)
	if err != nil {
		t.Fatal(err)
	}
	if resSPF.Pass || !resSPF.SinglePointFailure {
		t.Fatalf("expected Catastrophic single-point failure to fail gate, got %+v", resSPF)
	}

	p := 1e-3
	vote := &safety.FTANode{
		ID:   "VOTE_2OF3",
		Kind: safety.GateKofN,
		K:    2,
		Children: []*safety.FTANode{
			{ID: "IMU1", Kind: safety.GateBasic, Probability: p},
			{ID: "IMU2", Kind: safety.GateBasic, Probability: p},
			{ID: "IMU3", Kind: safety.GateBasic, Probability: p},
		},
	}
	resVote, err := safety.EvaluateFTA(vote, safety.SeverityMajor)
	if err != nil {
		t.Fatal(err)
	}
	wantVote := 3*p*p - 2*p*p*p
	if math.Abs(resVote.ExactTopProbPerFH-wantVote) > 1e-12 {
		t.Fatalf("2-of-3 exact prob mismatch: got %.14e want %.14e", resVote.ExactTopProbPerFH, wantVote)
	}
}
