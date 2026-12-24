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
package monitoradapter_test

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	monitoradapter "github.com/alexandremahdhaoui/udplb/internal/adapter/monitor"
	"github.com/alexandremahdhaoui/udplb/internal/types"
	"github.com/alexandremahdhaoui/udplb/internal/util"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func answerOnlyTheHealthProbeOfUDPRust(server net.PacketConn) {
	healthProbe := append([]byte{0x55, 0x55, 0x49, 0x44}, make([]byte, 16)...)
	buffer := make([]byte, 508)
	for {
		length, sender, err := server.ReadFrom(buffer)
		if err != nil {
			return
		}
		if bytes.HasPrefix(buffer[:length], healthProbe) {
			_, _ = server.WriteTo(buffer[:length], sender)
		}
	}
}

func TestAGameServerOfUDPRustCountsAsAvailable(t *testing.T) {
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = server.Close() }()
	go answerOnlyTheHealthProbeOfUDPRust(server)

	address := server.LocalAddr().(*net.UDPAddr)
	backend := uuid.New()
	monitor := monitoradapter.NewBackendState(
		map[uuid.UUID]types.BackendSpec{backend: {IP: address.IP, Port: address.Port}},
		20*time.Millisecond,
		500*time.Millisecond,
		util.NewWatcherMux(
			util.WatcherMuxRecommendedBufferSize,
			util.NonBlockingDispatchFunc[types.BackendStatusEntry],
		),
	)
	statuses, stopWatching := monitor.Watch()
	defer stopWatching()
	require.NoError(t, monitor.Run(context.Background()))

	select {
	case status := <-statuses:
		require.Equal(t, types.BackendStatusEntry{BackendId: backend, State: types.StateAvailable}, status)
	case <-time.After(5 * time.Second):
		t.Fatal("the monitor reported no status")
	}
	require.NoError(t, monitor.Close())
}
