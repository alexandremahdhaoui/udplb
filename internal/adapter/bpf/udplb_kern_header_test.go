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

package bpfadapter

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func directoryWithTheHeadersOfLibbpf(t *testing.T) string {
	t.Helper()
	module, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/cilium/ebpf").Output()
	require.NoError(t, err)

	include := t.TempDir()
	headers := filepath.Join(strings.TrimSpace(string(module)), "examples", "headers")
	require.NoError(t, os.Symlink(headers, filepath.Join(include, "bpf")))
	return include
}

func TestTheKernelCodeTakesTheByteOrderOfTheMachineThatBuildsIt(t *testing.T) {
	include := directoryWithTheHeadersOfLibbpf(t)
	require.NoError(t, os.Mkdir(filepath.Join(include, "asm"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(include, "asm", "byteorder.h"),
		[]byte("#include <linux/byteorder/big_endian.h>\n"), 0o600))

	macros, err := exec.Command("gcc", "-w", "-E", "-dM", "-I", include, "-I", filepath.Join(include, "bpf"),
		"udplb_kern.c").CombinedOutput()

	require.NoError(t, err, string(macros))
	require.Contains(t, string(macros), "#define __BIG_ENDIAN_BITFIELD")
	require.NotContains(t, string(macros), "#define __LITTLE_ENDIAN_BITFIELD")
}

func buildKernelCodeForThisMachine(t *testing.T) string {
	t.Helper()
	include := directoryWithTheHeadersOfLibbpf(t)

	program := filepath.Join(t.TempDir(), "kernel_harness")
	output, err := exec.Command("gcc", "-w", "-I", include, "-I", filepath.Join(include, "bpf"), "-I", ".",
		filepath.Join("kernelharness", "kernel_harness.c"), "-o", program).CombinedOutput()
	require.NoError(t, err, string(output))
	return program
}

func sendThroughKernelCode(t *testing.T, program string, datagram []byte) string {
	t.Helper()
	output, err := exec.Command(program, hex.EncodeToString(datagram)).Output()
	require.NoError(t, err)
	return string(output)
}

func TestTheKernelCodeForwardsTheDocumentedHeaderAndKeepsTheOrderOfEveryField(t *testing.T) {
	program := buildKernelCodeForThisMachine(t)
	session := uuid.MustParse("01020304-0506-0708-090a-0b0c0d0e0f10")
	forwarded := "forwarded 0a00000a 1f90 0102030405060708090a0b0c0d0e0f10 "

	documented := slices.Concat([]byte("UUID"), session[:])
	require.Contains(t, sendThroughKernelCode(t, program, documented), forwarded)

	frameOfUDPRust := slices.Concat([]byte{0x55, 0x55, 0x49, 0x44}, session[:], []byte{1, 133, 0x0a, 0x02, 0x68, 0x69})
	require.Contains(t, sendThroughKernelCode(t, program, frameOfUDPRust), forwarded)
}

func TestTheKernelCodePassesEveryOtherHeaderToTheMachine(t *testing.T) {
	program := buildKernelCodeForThisMachine(t)
	session := uuid.New()

	for name, datagram := range map[string][]byte{
		"reversed prefix":  slices.Concat([]byte("DIUU"), session[:]),
		"foreign prefix":   slices.Concat([]byte("UUIE"), session[:]),
		"one byte missing": slices.Concat([]byte("UUID"), session[:15]),
	} {
		t.Run(name, func(t *testing.T) {
			require.Contains(t, sendThroughKernelCode(t, program, datagram), "passed ")
		})
	}
}
