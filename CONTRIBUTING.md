# Contributing

**Build, test, and contribute to a session-aware UDP load balancer.**

## Quick start

```shell
git clone https://github.com/alexandremahdhaoui/udplb.git
cd udplb
sudo apt-get install clang libbpf-dev protobuf-compiler linux-headers-$(uname -r)
forge build generate-all
forge build udplb
forge test-all
```

Requires Go 1.22+ and [forge](https://github.com/alexandremahdhaoui/forge).

## How do I structure commits?

Each commit uses an emoji prefix and a structured body.

| Emoji | Meaning |
|-------|---------|
| ✨    | New feature |
| 🐛    | Bug fix |
| 📖    | Documentation |
| 🌱    | Minor change, refactor, or work-in-progress |

```text
✨ Short imperative summary (50 chars or less)

Why: Explain the motivation. What problem exists?

How: Describe the approach. What strategy did you choose?

What:

- pkg/foo/bar.go: description of change
- cmd/baz/main.go: description of change

How changes were verified:

- Unit tests for new logic (go test)
- forge test-all: all stages passed

Signed-off-by: Name <email>
```

Every commit requires `Signed-off-by`. Use `git commit -s` to add it automatically.

## How do I submit a pull request?

1. Create a feature branch: `git checkout -b feat/my-change`.
2. Run `forge test-all` and confirm all 5 stages pass.
3. Push and open a PR against `main`.

PR description format:

```text
## Summary
- 1-3 bullet points

## Test plan
- [ ] forge test-all passes
- [ ] Manual verification steps (if applicable)
```

## How do I run tests?

| Stage            | Command                       | What it checks                              |
|------------------|-------------------------------|---------------------------------------------|
| `lint-tags`      | `forge test run lint-tags`    | Build tag presence on all test files         |
| `lint-license`   | `forge test run lint-license` | LICENSE and the license header of every source file |
| `lint`           | `forge test run lint`         | golangci-lint                                |
| `unit`           | `forge test run unit`         | Unit tests                                   |
| `e2e`            | `forge test run e2e`          | 8 Ubuntu 24.04 VMs via libvirt (testenv-vm)  |

Run all stages sequentially (stops on first failure):

```shell
forge test-all
```

Use `forge test run unit` and `forge test run lint` for fast iteration during development. Save `forge test-all` for final validation before pushing.

### Test environment management

E2E tests provision 8 VMs (1 router, 1 client, 3 LBs, 3 backends) on a flat L2 network (`10.100.0.0/24`) with BGP ECMP routing. They require libvirt and [testenv-vm](https://github.com/alexandremahdhaoui/testenv-vm). See [docs/deployment.md](./docs/deployment.md) for the network topology.

```shell
forge test create-env e2e           # Provision VMs without running tests
forge test list-env e2e             # List active test environments
forge test get-env e2e <testID>     # Inspect a test environment (files, env vars, metadata)
forge test delete-env e2e <testID>  # Tear down VMs and clean up
```

Create a test environment to iterate on E2E tests without reprovisioning:

```shell
forge test create-env e2e           # Provision once
forge test run e2e <testID>         # Run tests against existing environment
forge test delete-env e2e <testID>  # Clean up when done
```

`virt-customize` builds the VM image as your normal user and needs a Linux kernel that your user can read. testenv-vm stops with an error when it finds none.

Ubuntu lets only root read the kernel. Run this command once, and again after an update installs a new kernel:

```shell
sudo chmod 0644 /boot/vmlinuz-*
```

WSL has no kernel in `/boot`. Run this command once on WSL:

```shell
sudo apt-get install --yes --no-install-recommends linux-image-virtual && sudo chmod 0644 /boot/vmlinuz-*
```

## How is the project structured?

```text
cmd/
  udplb/                     Entry point, bootstrap controllers
  udplb_test/                E2E test binary and setup
internal/
  adapter/
    bpf/                     eBPF program, DataStructureManager, double-buffered maps
    bgp/                     BGP route advertisement adapter
    cluster/                 Cluster topology (stubs)
    monitor/                 Backend monitoring adapter
    rlt/                     Reverse Lookup Table algorithms (6 variants)
    statemachine/            Generic state machines (array, hashmap, set, counter)
    vmagent/                 Test VM agent for E2E infrastructure
    wal/                     Write-Ahead Log implementation
  controller/
    dvds/                    Distributed Volatile Data Structure controller
  types/                     Core types, interfaces, State enum, WAL types
  util/                      WatcherMux, WorkerPool, RingBuffer, helpers
pkg/
  apis/
    common/v1alpha1/         Common protobuf definitions
    vmagent/v1alpha1/        VM agent protobuf definitions
docs/                        eBPF toolchain, ECMP references
hack/                        Shell scripts
test/
  e2e/                       E2E test definitions
```

## What does each build target do?

### Code generation

| Target               | Engine            | What it does                                          |
|----------------------|-------------------|-------------------------------------------------------|
| `generate-protobuf`  | `generic-builder` | Compile `.proto` files in `pkg/apis/` to Go via protoc |
| `generate-bpf`       | `go-gen-bpf`      | Compile `udplb_kern.c` to Go bindings via bpf2go       |
| `generate-all`       | `generic-builder` | Chain: `generate-protobuf` + `generate-bpf` + `go generate` |

### Build and format

| Target   | Engine       | What it does                                 |
|----------|-------------|----------------------------------------------|
| `format` | `go-format` | Format all Go source files                    |
| `udplb`  | `go-build`  | Build binary to `./build/bin/udplb` (CGO_ENABLED=0) |

### Test stages

| Stage           | Runner              | What it does                                          |
|-----------------|---------------------|-------------------------------------------------------|
| `lint-tags`     | `go-lint-tags`      | Verify every test file has a valid build tag            |
| `lint-license`  | `license-lint`      | Check LICENSE and the license header of every source file |
| `lint`          | `go-lint`           | Run golangci-lint                                      |
| `unit`          | `go-test`           | Run unit tests (`//go:build unit`)                     |
| `e2e`           | `go-test` + testenv | Provision 8 VMs, run E2E tests (`//go:build e2e`)     |

## What does each package do?

### `internal/adapter/`

| Package        | Purpose                                                        |
|----------------|----------------------------------------------------------------|
| `bpf`          | Load/manage eBPF XDP program, double-buffered maps, ring buffer |
| `bgp`          | Advertise backend routes via BGP                               |
| `cluster`      | Cluster topology discovery (stubs)                             |
| `monitor`      | Monitor backend health and state transitions                   |
| `rlt`          | 6 Reverse Lookup Table algorithms for session placement        |
| `statemachine` | Generic state machines: `array[T]`, `hashmap[E,K,V]`, `set[T]`, `counter` |
| `vmagent`      | gRPC agent running inside E2E test VMs                         |
| `wal`          | Write-Ahead Log with hash chain and auto-consent               |

### `internal/controller/`, `internal/types/`, `internal/util/`

| Package      | Purpose                                                      |
|--------------|--------------------------------------------------------------|
| `controller/dvds` | Wrap a StateMachine with WAL for distributed consensus  |
| `types`      | Core types (`Backend`, `Config`, `State`), interfaces (`Runnable`, `Watcher`, `StateMachine`, `WAL`, `Cluster`) |
| `util`       | `WatcherMux`, `WorkerPool`, `RingBuffer`, helper functions   |

### `pkg/apis/`

| Package              | Purpose                               |
|----------------------|---------------------------------------|
| `common/v1alpha1`    | Common protobuf definitions           |
| `vmagent/v1alpha1`   | VM agent gRPC service definitions     |

## How do I add a new build target or test stage?

All build targets and test stages live in `forge.yaml`. Forge provides built-in engines for Go projects.

Add a build target:

```yaml
build:
  - name: my-target
    src: ./path/to/source
    dest: ./path/to/output
    engine: forge://go-build
    spec:
      env:
        CGO_ENABLED: "0"
```

Add a test stage:

```yaml
test:
  - name: my-stage
    runner: forge://go-test
```

Run `forge docs-list` for available engines. See [forge documentation](https://github.com/alexandremahdhaoui/forge) for engine-specific configuration.

## What conventions must I follow?

- **Build tags**: every Go test file requires one of `unit`, `integration`, `e2e`, `benchmark`, or `functional`. The `lint-tags` stage enforces this.
- **License headers**: every source file requires the Apache 2.0 header with `Copyright <year> Alexandre Mahdhaoui`. Generated files and files below a `testdata` directory are exempt, so own C code never belongs below `testdata`. The `lint-license` stage enforces this.
- **Generated files**: never edit `zz_generated_*` files. Run `forge build generate-all` to regenerate.
- **Formatting**: run `forge build format` before committing. The `lint` stage catches style violations.
- **eBPF C code**: source lives in `internal/adapter/bpf/`. Compile with `forge build generate-bpf`. See [docs/ebpf.md](./docs/ebpf.md).
- **Protobuf**: `.proto` files live in `pkg/apis/`. Compile with `forge build generate-protobuf`.
- **Linting**: all lint stages must pass before merge. Run `forge test run lint-tags && forge test run lint-license && forge test run lint` to check locally.

## License

Apache 2.0. See [LICENSE](./LICENSE). By contributing, you agree to license your work under the same terms.
