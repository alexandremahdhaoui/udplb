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
package types

import (
	"encoding/binary"
	"io"
	"net"
	"os"

	"github.com/google/uuid"
	yaml "sigs.k8s.io/yaml/goyaml.v2"
)

type Assignment struct {
	BackendId uuid.UUID
	SessionId uuid.UUID
}

type BackendSpec struct {
	IP      net.IP
	Port    int
	MacAddr net.HardwareAddr

	State State
}

type BackendStatus struct {
	State State
}

type BackendStatusEntry struct {
	BackendId uuid.UUID
	State     State
}

const NCoordinates = 4

type Backend struct {
	Id     uuid.UUID
	Spec   BackendSpec
	Status BackendStatus

	coordinates [NCoordinates]uint32
}

func (b Backend) Coordinates() [NCoordinates]uint32 {
	return b.coordinates
}

func NewBackend(
	id uuid.UUID,
	spec BackendSpec,
	status BackendStatus,
) *Backend {
	h := id

	coordinates := [NCoordinates]uint32{}
	for i := range NCoordinates {
		coordinates[i] = binary.LittleEndian.Uint32(h[4*i : 4*(i+1)])
	}

	return &Backend{
		Id:          id,
		Spec:        spec,
		Status:      status,
		coordinates: coordinates,
	}
}

type BackendConfig struct {
	Enabled bool   `json:"enabled"`
	IP      string `json:"ip"`
	MAC     string `json:"mac"`
	Port    int    `json:"port"`
}

type Config struct {
	Ifname string `json:"ifname"`
	IP     string `json:"ip"`
	Port   uint16 `json:"port"`

	Backends []BackendConfig `json:"backends"`
}

func GetConfig(filepath string) (Config, error) {
	var (
		b   []byte
		err error
	)

	if filepath == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(filepath)
	}

	if err != nil {
		return Config{}, err
	}

	out := Config{}
	if err := yaml.Unmarshal(b, &out); err != nil {
		return Config{}, err
	}

	return out, nil
}

type FilterFunc[T any] func(obj T, entry T) bool

type (
	State int
)

const (
	StateUnknown State = iota

	StateAvailable

	StateUnschedulable

	StateUnavailable
)
