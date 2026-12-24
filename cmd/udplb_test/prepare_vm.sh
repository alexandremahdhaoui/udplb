#!/usr/bin/env bash

# Copyright 2026 Alexandre Mahdhaoui
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -o pipefail
set -o errexit
set -o nounset

__usage() {
    cat <<EOF
USAGE:
    ${0}

REQUIRED ENVS:
    - BASE_IMAGE: e.g. test/.tmp.nocloud_alpine.qcow2
    - OUT_IMAGE: e.g. test/.tmp.vm%d.qcow2
EOF
}

BASE_IMAGE="${1}"
OUT_IMAGE="${2}"

qemu-img create -F qcow2 -b "${BASE_IMAGE}" -f qcow2 "${OUT_IMAGE}" 10g

# We also need to setup readonly nfs
