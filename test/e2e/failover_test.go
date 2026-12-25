//go:build e2e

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

package e2e_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	e2eutil "github.com/alexandremahdhaoui/udplb/pkg/test/e2e"
)

const (
	untilTheEchoBackendReports         = 6 * time.Second
	untilTheHealthMonitorDropsABackend = 15 * time.Second
)

func TestBackendFailure(t *testing.T) {
	cfg, err := e2eutil.LoadTestenvConfig()
	require.NoError(t, err, "testenv configuration must be available -- run with 'forge test run e2e'")

	deployBinaries(t, cfg)
	defer cleanupAllProcesses(t, cfg)

	startEchoBackends(t, cfg)
	defer stopEchoBackends(t, cfg)
	startAllUdplb(t, cfg)
	defer stopAllUdplb(t, cfg)
	waitForBGPConvergence(t, cfg, bgpConvergenceTimeout)

	_ = runTrafficGen(t, cfg, 10, 100, 3*time.Second, 0)
	time.Sleep(untilTheEchoBackendReports)

	sshCmdIgnoreErr(testCtx(t), cfg, cfg.BE0IP, "pkill -f '[u]dplb-echo-backend' || true")
	time.Sleep(1 * time.Second)
	be0ReceivedBefore := backendTotalReceived(t, cfg, cfg.BE0IP)
	time.Sleep(untilTheHealthMonitorDropsABackend)

	sshCmd(t, testCtx(t), cfg, cfg.BE1IP, "truncate -s 0 /tmp/echo-backend.log")
	sshCmd(t, testCtx(t), cfg, cfg.BE2IP, "truncate -s 0 /tmp/echo-backend.log")

	_ = runTrafficGen(t, cfg, 20, 100, 5*time.Second, 0)

	be0Procs := sshCmd(t, testCtx(t), cfg, cfg.BE0IP, "pgrep -f '[u]dplb-echo-backend' || echo 'none'")
	require.Contains(t, be0Procs, "none", "be-0 echo-backend should not be running")

	be0ReceivedAfter := backendTotalReceived(t, cfg, cfg.BE0IP)
	require.Equal(t, be0ReceivedBefore, be0ReceivedAfter,
		"be-0 should receive no new packets after being stopped (before=%d, after=%d)",
		be0ReceivedBefore, be0ReceivedAfter)

	be1Log := collectEchoBackendLog(t, cfg, cfg.BE1IP)
	be2Log := collectEchoBackendLog(t, cfg, cfg.BE2IP)
	require.NotEmpty(t, be1Log, "be-1 should have received packets after be-0 failure")
	require.NotEmpty(t, be2Log, "be-2 should have received packets after be-0 failure")
}

func TestLBFailure(t *testing.T) {
	cfg, err := e2eutil.LoadTestenvConfig()
	require.NoError(t, err, "testenv configuration must be available -- run with 'forge test run e2e'")

	deployBinaries(t, cfg)
	defer cleanupAllProcesses(t, cfg)

	startEchoBackends(t, cfg)
	defer stopEchoBackends(t, cfg)
	startAllUdplb(t, cfg)
	defer stopAllUdplb(t, cfg)
	waitForBGPConvergence(t, cfg, bgpConvergenceTimeout)

	routesBefore := sshCmd(t, testCtx(t), cfg, cfg.RouterIP, "ip route show "+cfg.VIP)
	t.Logf("Routes before LB failure:\n%s", routesBefore)
	require.Contains(t, routesBefore, cfg.LB0IP, "initial routes should include lb-0")

	defer startFRROnLB0(cfg)
	sshCmdIgnoreErr(testCtx(t), cfg, cfg.LB0IP, "sudo pkill -f '[/]tmp/udplb' || true")
	sshCmdIgnoreErr(testCtx(t), cfg, cfg.LB0IP, "sudo systemctl stop frr")
	t.Log("Stopped lb-0 udplb and FRR -- waiting for BGP reconvergence")

	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		routeCtx, routeCancel := context.WithTimeout(context.Background(), operationTimeout)
		routes, err := runSSHCommand(routeCtx, cfg.SSHKeyPath, sshUser, cfg.RouterIP, "ip route show "+cfg.VIP)
		routeCancel()
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		if !strings.Contains(routes, cfg.LB0IP) {
			t.Log("BGP reconverged: lb-0 route removed from ECMP group")
			t.Logf("Routes after LB failure:\n%s", routes)

			require.Contains(t, routes, cfg.LB1IP, "routes should still include lb-1")
			require.Contains(t, routes, cfg.LB2IP, "routes should still include lb-2")
			return
		}
		time.Sleep(5 * time.Second)
	}

	require.Fail(t, "BGP did not reconverge within 120s after lb-0 failure")
}

func startFRROnLB0(cfg *e2eutil.TestenvConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	sshCmdIgnoreErr(ctx, cfg, cfg.LB0IP, "sudo systemctl start frr")
}

func TestLBFailureBGPSummary(t *testing.T) {
	cfg, err := e2eutil.LoadTestenvConfig()
	require.NoError(t, err, "testenv configuration must be available -- run with 'forge test run e2e'")

	waitForBGPConvergence(t, cfg, bgpConvergenceTimeout)

	summaryBefore := sshCmd(t, testCtx(t), cfg, cfg.RouterIP, "sudo vtysh -c 'show bgp summary'")
	t.Logf("BGP summary before lb-0 failure:\n%s", summaryBefore)
	for _, lbIP := range allLBIPs(cfg) {
		require.True(t, peerIsEstablished(summaryBefore, lbIP),
			"peer %s should be Established before failure", lbIP)
	}

	defer startFRROnLB0(cfg)
	sshCmdIgnoreErr(testCtx(t), cfg, cfg.LB0IP, "sudo systemctl stop frr")
	t.Log("Stopped FRR on lb-0 -- waiting for peer to drop")

	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		pollCtx, pollCancel := context.WithTimeout(context.Background(), operationTimeout)
		summary, err := runSSHCommand(pollCtx, cfg.SSHKeyPath, sshUser, cfg.RouterIP, "sudo vtysh -c 'show bgp summary'")
		pollCancel()
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		if !peerIsEstablished(summary, cfg.LB0IP) {
			t.Log("Confirmed: lb-0 is no longer in Established state")
			t.Logf("BGP summary after lb-0 failure:\n%s", summary)

			require.True(t, peerIsEstablished(summary, cfg.LB1IP), "lb-1 should remain Established")
			require.True(t, peerIsEstablished(summary, cfg.LB2IP), "lb-2 should remain Established")
			return
		}

		time.Sleep(5 * time.Second)
	}

	require.Fail(t, "lb-0 BGP peer did not drop within 120s after stopping FRR")
}
