//go:build unit

/*
 * Copyright 2026 Alexandre Mahdhaoui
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
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/alexandremahdhaoui/udplb/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const printTablesVariable = "UDPLB_PRINT_TABLES"

var tableShapes = []struct{ backends, length int }{
	{1, 7}, {2, 7}, {3, 7}, {5, 13}, {10, 23}, {40, 97}, {64, 197}, {3, 307},
}

func backendsWithRealIDs(count int) []*types.Backend {
	backends := make([]*types.Backend, count)
	for i := range count {
		id := uuid.NewSHA1(uuid.NameSpaceURL, fmt.Appendf(nil, "10.0.0.%d:8080", i+1))
		backends[i] = types.NewBackend(id, types.BackendSpec{}, types.BackendStatus{})
	}
	return backends
}

func backendIDPerSlot(backends []*types.Backend, length int) string {
	var ids strings.Builder
	for _, index := range ReverseCoordinatesLookupTable(backends, uint32(length)) {
		fmt.Fprintln(&ids, backends[index].Id)
	}
	return ids.String()
}

func tablesOfEveryShape() string {
	var tables strings.Builder
	for _, shape := range tableShapes {
		fmt.Fprintln(&tables, shape.backends, shape.length)
		tables.WriteString(backendIDPerSlot(backendsWithRealIDs(shape.backends), shape.length))
	}
	return tables.String()
}

func everyOrder(backends []*types.Backend, visit func([]*types.Backend)) {
	var place func(int)
	place = func(position int) {
		if position == len(backends) {
			visit(backends)
			return
		}
		for i := position; i < len(backends); i++ {
			backends[position], backends[i] = backends[i], backends[position]
			place(position + 1)
			backends[position], backends[i] = backends[i], backends[position]
		}
	}
	place(0)
}

func TestTheSameBackendsGiveTheSameTableInEveryRun(t *testing.T) {
	for _, shape := range tableShapes {
		t.Run(fmt.Sprintf("%d backends in %d slots", shape.backends, shape.length), func(t *testing.T) {
			backends := backendsWithRealIDs(shape.backends)
			first := backendIDPerSlot(backends, shape.length)
			for range 1000 {
				require.Equal(t, first, backendIDPerSlot(backends, shape.length))
			}
		})
	}
}

func TestTheOrderOfTheBackendsDoesNotChangeTheTable(t *testing.T) {
	for _, shape := range []struct{ backends, length int }{{3, 7}, {4, 13}, {5, 13}, {6, 13}} {
		t.Run(fmt.Sprintf("%d backends in %d slots", shape.backends, shape.length), func(t *testing.T) {
			first := backendIDPerSlot(backendsWithRealIDs(shape.backends), shape.length)
			everyOrder(backendsWithRealIDs(shape.backends), func(ordered []*types.Backend) {
				require.Equal(t, first, backendIDPerSlot(ordered, shape.length))
			})
		})
	}
}

func TestTwoProcessesComputeTheSameTables(t *testing.T) {
	if os.Getenv(printTablesVariable) != "" {
		fmt.Printf("<tables>%s</tables>", tablesOfEveryShape())
		return
	}

	printedTables := func() string {
		process := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
		process.Env = append(os.Environ(), printTablesVariable+"=1")
		printed, err := process.Output()
		require.NoError(t, err)
		_, rest, _ := strings.Cut(string(printed), "<tables>")
		tables, _, found := strings.Cut(rest, "</tables>")
		require.True(t, found)
		return tables
	}

	require.Equal(t, printedTables(), printedTables())
	require.Equal(t, tablesOfEveryShape(), printedTables())
}
