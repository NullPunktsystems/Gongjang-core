package spice

import "math"

func (c *Circuit) factorLinearTransientLU(
	idx *mnaIndex,
	dt float64,
	useTrap bool,
	gmin float64,
	luMat *denseMat,
	luPiv []int,
) error {
	clear(luMat.a)
	for i := 0; i < idx.numNodes; i++ {
		luMat.addA(i, i, gmin)
	}
	invDT := 1.0 / dt
	if useTrap {
		invDT = 2.0 / dt
	}
	for i := range idx.elems {
		ce := &idx.elems[i]
		e := &c.Elements[ce.elemIdx]
		if math.IsNaN(ce.value) || math.IsInf(ce.value, 0) || math.IsNaN(ce.g) || math.IsInf(ce.g, 0) {
			return ErrSingularMatrix
		}
		switch ce.kind {
		case ElemResistor:
			if len(e.Nodes) >= 2 && ce.value > 0 {
				luMat.stampG(ce.n0, ce.n1, ce.g)
			}
		case ElemCapacitor:
			if ce.capIdx >= 0 {
				luMat.stampG(ce.n0, ce.n1, ce.value*invDT)
			}
		case ElemInductor:
			if ce.indIdx >= 0 {
				br := ce.br
				if ce.n0 > 0 {
					luMat.addA(ce.n0-1, br, 1.0)
					luMat.addA(br, ce.n0-1, 1.0)
				}
				if ce.n1 > 0 {
					luMat.addA(ce.n1-1, br, -1.0)
					luMat.addA(br, ce.n1-1, -1.0)
				}
				luMat.addA(br, br, -ce.value*invDT)
			}
		case ElemVSource:
			if len(e.Nodes) >= 2 {
				br := ce.br
				if ce.n0 > 0 {
					luMat.addA(ce.n0-1, br, 1.0)
					luMat.addA(br, ce.n0-1, 1.0)
				}
				if ce.n1 > 0 {
					luMat.addA(ce.n1-1, br, -1.0)
					luMat.addA(br, ce.n1-1, -1.0)
				}
			}
		case ElemVCVS:
			if len(e.Nodes) >= 4 {
				br := ce.br
				if ce.n0 > 0 {
					luMat.addA(ce.n0-1, br, 1.0)
					luMat.addA(br, ce.n0-1, 1.0)
				}
				if ce.n1 > 0 {
					luMat.addA(ce.n1-1, br, -1.0)
					luMat.addA(br, ce.n1-1, -1.0)
				}
				if ce.n2 > 0 {
					luMat.addA(br, ce.n2-1, -ce.value)
				}
				if ce.n3 > 0 {
					luMat.addA(br, ce.n3-1, ce.value)
				}
			}
		case ElemVCCS:
			if len(e.Nodes) >= 4 {
				stampVCCS(luMat, ce.n0, ce.n1, ce.n2, ce.n3, ce.value)
			}
		}
	}
	return factorRealLU(luMat, luPiv)
}

func (c *Circuit) stampLinearTransientRHS(
	idx *mnaIndex,
	tNext, dt float64,
	useTrap bool,
	xPrev, capIPrev, indVPrev []float64,
	mat *denseMat,
) {
	clear(mat.b)
	invDT := 1.0 / dt
	if useTrap {
		invDT = 2.0 / dt
	}
	for i := range idx.elems {
		ce := &idx.elems[i]
		switch ce.kind {
		case ElemCapacitor:
			if ce.capIdx < 0 {
				continue
			}
			vPrev := nodeV(xPrev, ce.n0) - nodeV(xPrev, ce.n1)
			iEq := -(ce.value * invDT * vPrev)
			if useTrap {
				iEq -= capIPrev[ce.capIdx]
			}
			mat.stampCurrent(ce.n0, ce.n1, iEq)
		case ElemInductor:
			if ce.indIdx < 0 {
				continue
			}
			vEq := -(ce.value * invDT * xPrev[ce.br])
			if useTrap {
				vEq -= indVPrev[ce.indIdx]
			}
			mat.addB(ce.br, vEq)
		case ElemVSource:
			e := &c.Elements[ce.elemIdx]
			if len(e.Nodes) < 2 {
				continue
			}
			vVal := e.Wave.Eval(tNext)
			if ce.isDCZero {
				vVal = ce.value
			}
			mat.addB(ce.br, vVal)
		case ElemISource:
			e := &c.Elements[ce.elemIdx]
			if len(e.Nodes) < 2 {
				continue
			}
			iVal := e.Wave.Eval(tNext)
			if ce.isDCZero {
				iVal = ce.value
			}
			mat.stampCurrent(ce.n0, ce.n1, iVal)
		}
	}
}
