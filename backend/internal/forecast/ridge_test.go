package forecast

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestRidgeRecoversLinearFunction(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	var X [][]float64
	var y []float64
	for i := 0; i < 200; i++ {
		a, b := rng.Float64()*10, rng.Float64()*100
		X = append(X, []float64{a, b})
		y = append(y, 3+2*a-0.5*b)
	}
	r, err := FitRidge(X, y, 1e-9)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range [][]float64{{0, 0}, {5, 50}, {10, 3}} {
		want := 3 + 2*x[0] - 0.5*x[1]
		if got := r.Predict(x); math.Abs(got-want) > 1e-6 {
			t.Errorf("Predict(%v) = %.6f, want %.6f", x, got, want)
		}
	}
}

func TestRidgeLargeLambdaShrinksTowardMean(t *testing.T) {
	X := [][]float64{{1}, {2}, {3}, {4}, {5}}
	y := []float64{10, 20, 30, 40, 50}
	r, err := FitRidge(X, y, 1e9)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Predict([]float64{5}); math.Abs(got-30) > 0.01 {
		t.Fatalf("heavily regularised prediction = %.3f, want ≈ mean 30", got)
	}
}

func TestRidgeHandlesConstantFeature(t *testing.T) {
	X := [][]float64{{1, 7}, {2, 7}, {3, 7}, {4, 7}}
	y := []float64{2, 4, 6, 8}
	r, err := FitRidge(X, y, 1e-9)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Predict([]float64{5, 7}); math.Abs(got-10) > 1e-6 {
		t.Fatalf("Predict = %.6f, want 10", got)
	}
}

func TestRidgeRejectsBadInput(t *testing.T) {
	if _, err := FitRidge(nil, nil, 1); err == nil {
		t.Error("expected error for empty input")
	}
	if _, err := FitRidge([][]float64{{1, 2}, {3}}, []float64{1, 2}, 1); err == nil {
		t.Error("expected error for ragged matrix")
	}
	if _, err := FitRidge([][]float64{{1}}, []float64{1}, -1); err == nil {
		t.Error("expected error for negative lambda")
	}
}
