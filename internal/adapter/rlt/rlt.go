/*
 * Copyright 2025 Alexandre Mahdhaoui
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package rltadapter

import (
	"bytes"
	"slices"

	"github.com/alexandremahdhaoui/udplb/internal/types"
)

type Prime uint32

const (
	Prime307   Prime = 307
	Prime4071  Prime = 4071
	Prime65497 Prime = 65497
)

var (
	primes = []uint32{
		2, 3, 5, 7, 13, 17, 19, 31, 61, 89, 107, 127, 521, 607,
		1279, 2203, 2281, 3217, 4253, 4423, 9689, 9941, 11213,
		19937, 21701, 23209, 44497,
	}

	fib = []uint32{
		1, 1, 2, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233, 377, 610,
		987, 1587, 2584, 4181,
	}
)

const nCoordinates = types.NCoordinates

func ReverseCoordinatesLookupTable(
	availableBackends []*types.Backend,
	m uint32,
) []uint32 {
	out := make([]uint32, m)
	n := uint32(len(availableBackends))

	unset := make(map[uint32]struct{})
	for i := range m {
		unset[i] = struct{}{}
	}

	distribution := make(map[uint32]uint32, n)
	for i := range n {
		distribution[i] = m / n
	}

	coord := make([][nCoordinates]uint32, n)
	indicesByID := make([]uint32, n)
	for i, b := range availableBackends {
		coord[i] = b.Coordinates()
		indicesByID[i] = uint32(i)
	}
	slices.SortStableFunc(indicesByID, func(a, b uint32) int {
		return bytes.Compare(availableBackends[a].Id[:], availableBackends[b].Id[:])
	})

	prime := m
	shouldContinue := true
	for shouldContinue {
		for _, i := range indicesByID {
			for j := range nCoordinates {
				if distribution[i] < 1 {
					continue
				}

				mod := coord[i][j] % prime
				for k := range m / prime {
					idx := (k + 1) * mod
					if _, ok := unset[idx]; !ok {
						continue
					}

					out[idx] = i
					distribution[i] -= 1
					delete(unset, idx)
				}
			}
		}

		prime, shouldContinue = nextPrime(prime)
		shouldContinue = shouldContinue && isNotFullyDistributed(distribution)
	}

	var filled uint32
	for slot := range m {
		if _, isUnset := unset[slot]; isUnset {
			out[slot] = indicesByID[filled%n]
			filled++
		}
	}

	return out
}

func nextPrime(current uint32) (uint32, bool) {
	for i := range len(primes) {
		j := (len(primes) - 1) - i
		if primes[j] < current {
			return primes[j], true
		}
	}
	return 0, false
}

func isNotFullyDistributed(distribution map[uint32]uint32) bool {
	for _, v := range distribution {
		if v > 0 {
			return true
		}
	}
	return false
}

func ShardedLookupTable(
	availableBackends []types.Backend,
	lookupTableLength uint32,
) []uint32 {
	panic("unimplemented")
}

func RobustFibLookupTable(
	availableBackends []*types.Backend,
	m uint32,
) []uint32 {
	n := uint32(len(availableBackends))
	rem := m % n

	distribution := make(map[uint32]uint32, n)
	banned := make(map[uint32]struct{}, n)
	for j := range n {
		distribution[j] = m / n
	}

	lup := make(map[uint32]uint32, m)

	M := make([]uint32, n)
	for j := range n {
		mod := availableBackends[j].Coordinates()[0] % m
		M[j] = mod

		lup[mod] = j
		distribution[j] -= 1
	}

	for i := range len(fib) {
		for j := range n {
			if uint32(len(banned)) == n {
				goto exitLoop
			}

			if distribution[j] < 1 {
				continue
			}

			for range fib[i] {
				if distribution[j] < 1 {
					banned[j] = struct{}{}
					break
				}

				Mj := M[j] + 1
				for {
					if Mj > m-1 {
						Mj = 0
					}

					if _, ok := lup[Mj]; !ok {
						break
					}

					Mj++
				}

				M[j] = Mj
				lup[Mj] = j
				distribution[j] -= 1
			}
		}
	}

exitLoop:
	var i, j uint32
	for i = range n {
		if j > rem-1 {
			break
		}

		if _, ok := lup[i]; ok {
			continue
		}

		lup[i] = j
		j++
	}

	out := make([]uint32, m)
	for k, v := range lup {
		out[k] = v
	}

	return out
}

func RobustSimpleLookupTable(
	availableBackends []*types.Backend,
	lookupTableLength uint32,
) []uint32 {
	n := uint32(len(availableBackends))
	m := uint32(lookupTableLength)
	rem := m % n

	distribution := make(map[uint32]uint32, n)
	banned := make(map[uint32]struct{})
	for j := range n {
		distribution[j] = m / n
	}

	lup := make(map[uint32]uint32, m)

	M := make([]uint32, n)
	for j := range n {
		mod := availableBackends[j].Coordinates()[0] % m
		M[j] = mod

		lup[mod] = j
		distribution[j] -= 1
	}

	for uint32(len(banned)) != n {
		for j := range n {
			if distribution[j] < 1 {
				banned[j] = struct{}{}
				continue
			}

			Mj := M[j] + 1

			for {
				if Mj > m-1 {
					Mj = 0
				}

				if _, ok := lup[Mj]; !ok {
					break
				}

				Mj++
			}

			M[j] = Mj
			lup[Mj] = j
			distribution[j] -= 1
		}
	}

	var i, j uint32
	for i = range n {
		if j > rem-1 {
			break
		}

		if _, ok := lup[i]; ok {
			continue
		}

		lup[i] = j
		j++
	}

	out := make([]uint32, m)
	for k, v := range lup {
		out[k] = v
	}

	return out
}

func NaiveFibLookupTable(
	availableBackends []*types.Backend,
	lookupTableLength uint32,
) []uint32 {
	var n, m, j, k, currentEntry uint32

	n = uint32(len(availableBackends))
	m = uint32(lookupTableLength)

	j = 0
	k = 0
	currentEntry = 0

	banned := 0
	banList := make(map[uint32]struct{}, n)
	distribution := make(map[uint32]uint32, n)
	for i := range n {
		distribution[i] = (m / n) + 1
	}

	out := make([]uint32, m)
	for i := range m {
		out[i] = currentEntry

		distribution[currentEntry] -= 1
		if distribution[currentEntry] < 1 {
			banned += 1
			banList[currentEntry] = struct{}{}
			goto nextentry
		}

		k += 1
		if k < fib[j] {
			continue
		}

	nextentry:
		k = 0
		currentEntry += 1
		if currentEntry < n {
			continue
		}

		currentEntry = 0
		j += 1
		if j < uint32(len(fib)-1) {
			j = 0
		}

		if _, ok := banList[currentEntry]; ok {
			goto nextentry
		}
	}

	return out
}

func SimpleLookupTable(
	availableBackends []*types.Backend,
	lookupTableLength uint32,
) []uint32 {
	m := uint32(lookupTableLength)
	out := make([]uint32, m)

	for i := range m {
		out[i] = i % uint32(len(availableBackends))
	}

	return out
}
