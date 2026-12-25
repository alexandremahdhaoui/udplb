//go:build unit && go1.25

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
package controller

import (
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	bpfadapter "github.com/alexandremahdhaoui/udplb/internal/adapter/bpf"
	"github.com/alexandremahdhaoui/udplb/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type refusingKernel struct {
	bpfadapter.DataStructureManager
	refusals int
	tries    []time.Time
	servers  []string
	sessions map[uuid.UUID]uint32
}

func (k *refusingKernel) SetObjects(servers []types.Backend, _ []uint32, sessions map[uuid.UUID]uint32) error {
	k.tries = append(k.tries, time.Now())
	if k.refusals > 0 {
		k.refusals--
		return errors.New("the kernel refuses the map")
	}
	k.sessions = sessions
	k.servers = nil
	for _, server := range servers {
		k.servers = append(k.servers, server.Spec.IP.String())
	}
	return nil
}

func startHealthLoop(
	t *testing.T,
	kernel *refusingKernel,
	serverCount int,
	sessions ...uuid.UUID,
) func(server int, state types.State) {
	t.Helper()
	var config types.Config
	for i := range serverCount {
		config.Backends = append(config.Backends, types.BackendConfig{
			Enabled: true,
			IP:      fmt.Sprintf("10.0.0.%d", i+1),
			MAC:     "aa:bb:cc:dd:ee:ff",
			Port:    8080,
		})
	}
	backends, err := buildBackends(config)
	require.NoError(t, err)

	health := make(chan types.BackendStatusEntry)
	c := &Controller{
		backends:        backends,
		lookupTableSize: computeLookupTableSize(serverCount),
		bpfMgr:          kernel,
		sessionMap:      make(map[uuid.UUID]uuid.UUID),
		healthCh:        health,
	}
	for i, session := range sessions {
		c.sessionMap[session] = backends[i].Id
	}
	go c.healthLoop(t.Context())
	return func(server int, state types.State) {
		health <- types.BackendStatusEntry{BackendId: backends[server].Id, State: state}
	}
}

func TestADeadServerLeavesTheKernelAfterRefusedWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kernel := &refusingKernel{refusals: 3}
		setHealth := startHealthLoop(t, kernel, 3)

		setHealth(1, types.StateUnavailable)
		time.Sleep(time.Minute)
		synctest.Wait()

		require.Equal(t, []string{"10.0.0.1", "10.0.0.3"}, kernel.servers)
		require.Len(t, kernel.tries, 4)
	})
}

func TestTheWaitAfterARefusedWriteDoublesUntilOneSecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kernel := &refusingKernel{refusals: 11}
		setHealth := startHealthLoop(t, kernel, 3)

		setHealth(1, types.StateUnavailable)
		time.Sleep(time.Minute)
		synctest.Wait()

		var waits []time.Duration
		for i := 1; i < len(kernel.tries); i++ {
			waits = append(waits, kernel.tries[i].Sub(kernel.tries[i-1]))
		}
		require.Equal(t, []time.Duration{
			5 * time.Millisecond,
			10 * time.Millisecond,
			20 * time.Millisecond,
			40 * time.Millisecond,
			80 * time.Millisecond,
			160 * time.Millisecond,
			320 * time.Millisecond,
			640 * time.Millisecond,
			time.Second,
			time.Second,
			time.Second,
		}, waits)
	})
}

func TestAChangeDuringTheWaitReachesTheKernelWithTheNextWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kernel := &refusingKernel{refusals: 10}
		setHealth := startHealthLoop(t, kernel, 4)

		setHealth(1, types.StateUnavailable)
		time.Sleep(1700 * time.Millisecond)
		synctest.Wait()
		require.Len(t, kernel.tries, 9)
		kernel.refusals = 0

		setHealth(2, types.StateUnavailable)
		synctest.Wait()
		require.Equal(t, []string{"10.0.0.1", "10.0.0.4"}, kernel.servers)

		time.Sleep(time.Minute)
		synctest.Wait()
		require.Len(t, kernel.tries, 10)
	})
}

func TestASessionStaysWhenItsServerComesBackBeforeAWriteWorks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		onServerZero, onServerOne := uuid.New(), uuid.New()
		kernel := &refusingKernel{refusals: 1}
		setHealth := startHealthLoop(t, kernel, 3, onServerZero, onServerOne)

		setHealth(1, types.StateUnavailable)
		setHealth(1, types.StateAvailable)
		time.Sleep(time.Minute)
		synctest.Wait()

		require.Equal(t, map[uuid.UUID]uint32{onServerZero: 0, onServerOne: 1}, kernel.sessions)
	})
}

func TestTheFirstWaitIsShortAgainAfterAWriteThatWorked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kernel := &refusingKernel{refusals: 8}
		setHealth := startHealthLoop(t, kernel, 3)
		setHealth(1, types.StateUnavailable)
		time.Sleep(time.Minute)
		synctest.Wait()

		kernel.refusals = 1
		setHealth(1, types.StateAvailable)
		time.Sleep(5 * time.Millisecond)
		synctest.Wait()

		require.Equal(t, []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}, kernel.servers)
	})
}
