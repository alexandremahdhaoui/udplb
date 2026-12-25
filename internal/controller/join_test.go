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
package controller

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	bpfadapter "github.com/alexandremahdhaoui/udplb/internal/adapter/bpf"
	"github.com/alexandremahdhaoui/udplb/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type kernelTables struct {
	servers  []types.Backend
	lookup   []uint32
	sessions map[uuid.UUID]uint32
}

type kernelWithJoins struct {
	bpfadapter.DataStructureManager
	mu          sync.Mutex
	active      kernelTables
	writes      int
	duringWrite func()
	reports     chan types.Assignment
}

func (k *kernelWithJoins) WatchAssignment() (<-chan types.Assignment, func()) {
	return k.reports, func() {}
}

func (k *kernelWithJoins) SetObjects(servers []types.Backend, lookup []uint32, sessions map[uuid.UUID]uint32) error {
	written := kernelTables{servers: servers, lookup: lookup, sessions: maps.Clone(sessions)}
	if k.duringWrite != nil {
		k.duringWrite()
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.active = written
	k.writes++
	return nil
}

func (k *kernelWithJoins) sendPacket(session uuid.UUID) (server uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	index, isKnown := k.active.indexOf(session)
	if !isKnown {
		k.active.sessions[session] = index
		k.reports <- types.Assignment{SessionId: session, BackendId: k.active.servers[index].Id}
	}
	return k.active.servers[index].Id
}

func (k *kernelWithJoins) wouldSendTo(session uuid.UUID) (server uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	index, _ := k.active.indexOf(session)
	return k.active.servers[index].Id
}

func (t kernelTables) indexOf(session uuid.UUID) (index uint32, isKnown bool) {
	if index, isKnown = t.sessions[session]; isKnown {
		return index, true
	}
	var hash uint32
	for _, octet := range session {
		hash = uint32(int32(int8(octet))) + (hash << 6) + (hash << 16) - hash
	}
	return t.lookup[hash%uint32(len(t.lookup))], false
}

func (k *kernelWithJoins) writeCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.writes
}

func startWithJoins(t *testing.T) (*kernelWithJoins, *Controller, chan types.BackendStatusEntry) {
	t.Helper()
	var config types.Config
	for _, ip := range []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4", "10.0.0.5"} {
		config.Backends = append(config.Backends, types.BackendConfig{
			Enabled: true,
			IP:      ip,
			MAC:     "aa:bb:cc:dd:ee:ff",
			Port:    8080,
		})
	}
	backends, err := buildBackends(config)
	require.NoError(t, err)

	kernel := &kernelWithJoins{reports: make(chan types.Assignment, 2000)}
	health := make(chan types.BackendStatusEntry)
	c := &Controller{
		backends:          backends,
		lookupTableSize:   computeLookupTableSize(len(backends)),
		bpfMgr:            kernel,
		sessionMap:        make(map[uuid.UUID]uuid.UUID),
		misplacedSessions: make(chan struct{}, 1),
		healthCh:          health,
	}
	require.NoError(t, c.recomputeAndApply())

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c.startAssignmentLoop(ctx)
	go c.healthLoop(ctx)
	return kernel, c, health
}

func TestPlayersWhoJoinHealthyServersDuringAWriteStayThere(t *testing.T) {
	kernel, c, health := startWithJoins(t)
	failing := c.backends[1].Id
	placement := make(map[uuid.UUID]uuid.UUID)
	joined := make(chan struct{})
	kernel.duringWrite = sync.OnceFunc(func() {
		defer close(joined)
		for number := range 1000 {
			session := numberedSession(number)
			if server := kernel.sendPacket(session); server != failing {
				placement[session] = server
			}
		}
	})

	health <- types.BackendStatusEntry{BackendId: failing, State: types.StateUnavailable}
	<-joined
	require.NotEmpty(t, placement)

	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for session, server := range placement {
			if c.sessionMap[session] != server || kernel.wouldSendTo(session) != server {
				return false
			}
		}
		return kernel.writeCount() > 1
	}, 10*time.Second, time.Millisecond)
	for session, server := range placement {
		require.Equal(t, server, kernel.sendPacket(session))
	}
}

func TestTheFirstPlayerAfterTheStartIsRemembered(t *testing.T) {
	for range 300 {
		lb := startLoadBalancer(t, 3)
		session := uuid.New()
		lb.assignments.Chan <- bpfadapter.Assignment{SessionId: session, BackendId: lb.controller.backends[0].Id}
		require.Eventually(t, func() bool {
			lb.controller.mu.Lock()
			defer lb.controller.mu.Unlock()
			return len(lb.controller.sessionMap) == 1
		}, 5*time.Second, time.Millisecond)
	}
}

func TestAPlayerWhoJoinsWithTheCurrentTableStartsNoWrite(t *testing.T) {
	kernel, c, _ := startWithJoins(t)
	for number := range 1000 {
		kernel.sendPacket(numberedSession(number))
	}
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.sessionMap) == 1000
	}, 10*time.Second, time.Millisecond)
	require.Empty(t, c.misplacedSessions)
	require.Equal(t, 1, kernel.writeCount())
}

func TestTheFirstServerOfAPlayerWinsWhenTheKernelReportsASecondOne(t *testing.T) {
	kernel, c, health := startWithJoins(t)
	first := c.backends[0].Id
	everyPlayerIsOnTheFirstServer := func() bool {
		for number := range 100 {
			if kernel.sendPacket(numberedSession(number)) != first {
				return false
			}
		}
		return true
	}

	c.mu.Lock()
	for number := range 100 {
		session := numberedSession(number)
		kernel.reports <- types.Assignment{SessionId: session, BackendId: first}
		kernel.sendPacket(session)
	}
	c.mu.Unlock()
	require.Eventually(t, everyPlayerIsOnTheFirstServer, 10*time.Second, time.Millisecond)

	writes := kernel.writeCount()
	health <- types.BackendStatusEntry{BackendId: c.backends[1].Id, State: types.StateUnavailable}
	require.Eventually(t, func() bool { return kernel.writeCount() > writes }, 10*time.Second, time.Millisecond)
	require.True(t, everyPlayerIsOnTheFirstServer())
}
