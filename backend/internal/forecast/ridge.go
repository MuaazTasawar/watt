package forecast

import (
	"errors"
	"math"

	"gonum.org/v1/gonum/mat"
)

// Ridge is an L2-regularised linear regression. Features are standardised
// before fitting so one lambda treats all features fairly; the intercept is
// not penalised.
type Ridge struct {
	Mean      []float64 `json:"mean"`
	Std       []float64 `json:"std"`
	Coef      []float64 `json:"coef"` // in standardised feature space
	Intercept float64   `json:"intercept"`
	Lambda    float64   `json:"lambda"`
}

// FitRidge solves (ZᵀZ + λI)β = Zᵀ(y - ȳ) with a Cholesky factorisation,
// where Z is the standardised design matrix.
func FitRidge(X [][]float64, y []float64, lambda float64) (*Ridge, error) {
	n := len(X)
	if n == 0 || n != len(y) {
		return nil, errors.New("ridge: X and y must be non-empty and the same length")
	}
	p := len(X[0])
	if p == 0 {
		return nil, errors.New("ridge: no features")
	}
	if lambda < 0 {
		return nil, errors.New("ridge: lambda must be >= 0")
	}

	mean := make([]float64, p)
	std := make([]float64, p)
	for _, row := range X {
		if len(row) != p {
			return nil, errors.New("ridge: ragged feature matrix")
		}
		for j, v := range row {
			mean[j] += v
		}
	}
	for j := range mean {
		mean[j] /= float64(n)
	}
	for _, row := range X {
		for j, v := range row {
			d := v - mean[j]
			std[j] += d * d
		}
	}
	for j := range std {
		std[j] = math.Sqrt(std[j] / float64(n))
		if std[j] < 1e-12 {
			std[j] = 1 // constant feature: standardises to 0, coefficient stays 0
		}
	}

	var yMean float64
	for _, v := range y {
		yMean += v
	}
	yMean /= float64(n)

	Z := mat.NewDense(n, p, nil)
	yc := mat.NewVecDense(n, nil)
	for i, row := range X {
		for j, v := range row {
			Z.Set(i, j, (v-mean[j])/std[j])
		}
		yc.SetVec(i, y[i]-yMean)
	}

	var ztz mat.SymDense
	ztz.SymOuterK(1, Z.T()) // ZᵀZ
	reg := ztz.SymmetricDim()
	A := mat.NewSymDense(reg, nil)
	for i := 0; i < reg; i++ {
		for j := i; j < reg; j++ {
			v := ztz.At(i, j)
			if i == j {
				v += lambda
			}
			A.SetSym(i, j, v)
		}
	}
	var zty mat.VecDense
	zty.MulVec(Z.T(), yc)

	var chol mat.Cholesky
	if ok := chol.Factorize(A); !ok {
		return nil, errors.New("ridge: matrix not positive definite (increase lambda)")
	}
	var beta mat.VecDense
	if err := chol.SolveVecTo(&beta, &zty); err != nil {
		return nil, err
	}
	coef := make([]float64, p)
	for j := range coef {
		coef[j] = beta.AtVec(j)
	}
	return &Ridge{Mean: mean, Std: std, Coef: coef, Intercept: yMean, Lambda: lambda}, nil
}

// Predict evaluates the model for one feature vector.
func (r *Ridge) Predict(x []float64) float64 {
	out := r.Intercept
	for j, v := range x {
		out += r.Coef[j] * (v - r.Mean[j]) / r.Std[j]
	}
	return out
}
