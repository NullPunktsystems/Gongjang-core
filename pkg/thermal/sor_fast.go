package thermal

func (s *pdeSystem) runSORSteadyNoClampRad(
	t []float64,
	omega float64,
	maxIter int,
	tolC float64,
	gBase, baseSinkRHS, ambC, ambK, ambK2, radCoeff float64,
) (int, bool) {
	nx, ny := s.nx, s.ny
	cells := s.cells
	rightParity := (nx - 1) & 1

	updateCellRad := func(idx int, rhs float64, c *cellStencil) float64 {
		tc := t[idx]
		tk := tc + kelvinOffset
		if tk < 50.0 {
			tk = 50.0
		} else if tk > 2000.0 {
			tk = 2000.0
		}
		gRad := radCoeff * (tk*tk + ambK2) * (tk + ambK)
		diag := c.gNeighbors + gBase + gRad
		rhs += gRad * ambC
		tNew := tc + omega*(rhs/diag-tc)
		if tNew < minTempBoundC {
			tNew = minTempBoundC
		} else if tNew > maxTempBoundC {
			tNew = maxTempBoundC
		}
		t[idx] = tNew
		diff := tNew - tc
		if diff < 0 {
			return -diff
		}
		return diff
	}

	for iter := 1; iter <= maxIter; iter++ {
		maxDiff := 0.0

		for parity := range 2 {
			// Bottom boundary row (iy = 0).
			for ix := parity; ix < nx; ix += 2 {
				c := &cells[ix]
				rhs := c.qCompW + baseSinkRHS + c.gN*t[ix+nx]
				if ix > 0 {
					rhs += c.gW * t[ix-1]
				}
				if ix+1 < nx {
					rhs += c.gE * t[ix+1]
				}
				if diff := updateCellRad(ix, rhs, c); diff > maxDiff {
					maxDiff = diff
				}
			}

			// Interior rows (1 <= iy < ny-1).
			for iy := 1; iy < ny-1; iy++ {
				row := iy * nx
				tRow := t[row : row+nx]
				tS := t[row-nx : row]
				tN := t[row+nx : row+2*nx]
				cRow := cells[row : row+nx]

				rowParity := (iy + parity) & 1
				if rowParity == 0 {
					c := &cRow[0]
					rhs := c.qCompW + baseSinkRHS + c.gE*tRow[1] + c.gS*tS[0] + c.gN*tN[0]
					if diff := updateCellRad(row, rhs, c); diff > maxDiff {
						maxDiff = diff
					}
				}

				ixStartInterior := 1 + ((iy + parity + 1) & 1)
				for ix := ixStartInterior; ix < nx-1; ix += 2 {
					c := &cRow[ix]
					tc := tRow[ix]
					tk := tc + kelvinOffset
					if tk < 50.0 {
						tk = 50.0
					} else if tk > 2000.0 {
						tk = 2000.0
					}
					gRad := radCoeff * (tk*tk + ambK2) * (tk + ambK)
					rhs := c.qCompW + baseSinkRHS +
						c.gW*tRow[ix-1] + c.gE*tRow[ix+1] +
						c.gS*tS[ix] + c.gN*tN[ix] + gRad*ambC
					diag := c.gNeighbors + gBase + gRad
					tNew := tc + omega*(rhs/diag-tc)
					if tNew < minTempBoundC {
						tNew = minTempBoundC
					} else if tNew > maxTempBoundC {
						tNew = maxTempBoundC
					}
					diff := tNew - tc
					if diff < 0 {
						diff = -diff
					}
					if diff > maxDiff {
						maxDiff = diff
					}
					tRow[ix] = tNew
				}

				if rowParity == rightParity {
					ix := nx - 1
					c := &cRow[ix]
					rhs := c.qCompW + baseSinkRHS + c.gW*tRow[ix-1] + c.gS*tS[ix] + c.gN*tN[ix]
					if diff := updateCellRad(row+ix, rhs, c); diff > maxDiff {
						maxDiff = diff
					}
				}
			}

			// Top boundary row (iy = ny-1).
			row := (ny - 1) * nx
			for ix := ((ny - 1) + parity) & 1; ix < nx; ix += 2 {
				idx := row + ix
				c := &cells[idx]
				rhs := c.qCompW + baseSinkRHS + c.gS*t[idx-nx]
				if ix > 0 {
					rhs += c.gW * t[idx-1]
				}
				if ix+1 < nx {
					rhs += c.gE * t[idx+1]
				}
				if diff := updateCellRad(idx, rhs, c); diff > maxDiff {
					maxDiff = diff
				}
			}
		}

		if iter%16 == 0 {
			dcShift := s.applyDCBalanceShift(t)
			if dcShift < 0 {
				dcShift = -dcShift
			}
			if dcShift > maxDiff {
				maxDiff = dcShift
			}
		}

		if maxDiff < tolC {
			return iter, true
		}
	}
	return maxIter, false
}

func (s *pdeSystem) runSORNoClampLinear(
	t, invDiag, invDtCap, tPrev []float64,
	omega float64,
	maxIter int,
	tolC, baseSinkRHS float64,
	isTransient bool,
) (int, bool) {
	nx, ny := s.nx, s.ny
	cells := s.cells
	rightParity := (nx - 1) & 1

	updateCell := func(idx int, rhs float64) float64 {
		tc := t[idx]
		if isTransient {
			rhs += invDtCap[idx] * tPrev[idx]
		}
		tNew := tc + omega*(rhs*invDiag[idx]-tc)
		if tNew < minTempBoundC {
			tNew = minTempBoundC
		} else if tNew > maxTempBoundC {
			tNew = maxTempBoundC
		}
		t[idx] = tNew
		diff := tNew - tc
		if diff < 0 {
			return -diff
		}
		return diff
	}

	for iter := 1; iter <= maxIter; iter++ {
		maxDiff := 0.0

		for parity := range 2 {
			// Bottom boundary row (iy = 0).
			for ix := parity; ix < nx; ix += 2 {
				c := &cells[ix]
				rhs := c.qCompW + baseSinkRHS + c.gN*t[ix+nx]
				if ix > 0 {
					rhs += c.gW * t[ix-1]
				}
				if ix+1 < nx {
					rhs += c.gE * t[ix+1]
				}
				if diff := updateCell(ix, rhs); diff > maxDiff {
					maxDiff = diff
				}
			}

			// Interior rows (1 <= iy < ny-1).
			for iy := 1; iy < ny-1; iy++ {
				row := iy * nx
				tRow := t[row : row+nx]
				tS := t[row-nx : row]
				tN := t[row+nx : row+2*nx]
				cRow := cells[row : row+nx]
				invRow := invDiag[row : row+nx]

				rowParity := (iy + parity) & 1
				if rowParity == 0 {
					c := &cRow[0]
					rhs := c.qCompW + baseSinkRHS + c.gE*tRow[1] + c.gS*tS[0] + c.gN*tN[0]
					if diff := updateCell(row, rhs); diff > maxDiff {
						maxDiff = diff
					}
				}

				ixStartInterior := 1 + ((iy + parity + 1) & 1)
				if isTransient {
					capRow := invDtCap[row : row+nx]
					prevRow := tPrev[row : row+nx]
					for ix := ixStartInterior; ix < nx-1; ix += 2 {
						c := &cRow[ix]
						tc := tRow[ix]
						rhs := c.qCompW + baseSinkRHS +
							c.gW*tRow[ix-1] + c.gE*tRow[ix+1] +
							c.gS*tS[ix] + c.gN*tN[ix] + capRow[ix]*prevRow[ix]
						tNew := tc + omega*(rhs*invRow[ix]-tc)
						if tNew < minTempBoundC {
							tNew = minTempBoundC
						} else if tNew > maxTempBoundC {
							tNew = maxTempBoundC
						}
						diff := tNew - tc
						if diff < 0 {
							diff = -diff
						}
						if diff > maxDiff {
							maxDiff = diff
						}
						tRow[ix] = tNew
					}
				} else {
					for ix := ixStartInterior; ix < nx-1; ix += 2 {
						c := &cRow[ix]
						tc := tRow[ix]
						rhs := c.qCompW + baseSinkRHS +
							c.gW*tRow[ix-1] + c.gE*tRow[ix+1] +
							c.gS*tS[ix] + c.gN*tN[ix]
						tNew := tc + omega*(rhs*invRow[ix]-tc)
						if tNew < minTempBoundC {
							tNew = minTempBoundC
						} else if tNew > maxTempBoundC {
							tNew = maxTempBoundC
						}
						diff := tNew - tc
						if diff < 0 {
							diff = -diff
						}
						if diff > maxDiff {
							maxDiff = diff
						}
						tRow[ix] = tNew
					}
				}

				if rowParity == rightParity {
					ix := nx - 1
					c := &cRow[ix]
					rhs := c.qCompW + baseSinkRHS + c.gW*tRow[ix-1] + c.gS*tS[ix] + c.gN*tN[ix]
					if diff := updateCell(row+ix, rhs); diff > maxDiff {
						maxDiff = diff
					}
				}
			}

			// Top boundary row (iy = ny-1).
			row := (ny - 1) * nx
			for ix := ((ny - 1) + parity) & 1; ix < nx; ix += 2 {
				idx := row + ix
				c := &cells[idx]
				rhs := c.qCompW + baseSinkRHS + c.gS*t[idx-nx]
				if ix > 0 {
					rhs += c.gW * t[idx-1]
				}
				if ix+1 < nx {
					rhs += c.gE * t[idx+1]
				}
				if diff := updateCell(idx, rhs); diff > maxDiff {
					maxDiff = diff
				}
			}
		}

		if !isTransient && iter%16 == 0 {
			dcShift := s.applyDCBalanceShift(t)
			if dcShift < 0 {
				dcShift = -dcShift
			}
			if dcShift > maxDiff {
				maxDiff = dcShift
			}
		}

		if maxDiff < tolC {
			return iter, true
		}
	}
	return maxIter, false
}
