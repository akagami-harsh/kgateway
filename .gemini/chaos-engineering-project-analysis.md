# kgateway Chaos Engineering/Fault Injection Project Analysis

## Project Overview

**LFX Mentorship Project**: CNCF - kgateway: Add Chaos Engineering / fault injection support (2026 Term 1)

**Mentors**:
- Primary: Omar Hammami (@puertomontt)
- Secondary: Tim Flannagan (@timflannagan)

**Upstream Issue**: [kgateway-dev/kgateway#11188](https://github.com/kgateway-dev/kgateway/issues/11188)

---

## 1. Codebase Analysis

### 1.1 Project Architecture

kgateway is a **dual control plane** implementing the Kubernetes Gateway API for both **Envoy** and **agentgateway**. Key characteristics:

- **Built on KRT** (Kubernetes Declarative Controller Runtime from Istio)
- **Plugin-based architecture** for extensibility
- **Policy attachment** via `targetRefs` or `targetSelectors`
- **Translation pipeline**: Policy → IR → xDS (Envoy config)

### 1.2 Key Directories

| Directory | Purpose |
|-----------|---------|
| `api/v1alpha1/kgateway/` | CRD type definitions (Go structs with kubebuilder markers) |
| `pkg/kgateway/extensions2/plugins/` | Plugin implementations |
| `pkg/kgateway/extensions2/plugins/trafficpolicy/` | TrafficPolicy plugin (our target) |
| `pkg/pluginsdk/` | Plugin SDK interfaces |
| `pkg/pluginsdk/filters/` | Filter stage definitions |
| `test/e2e/features/` | E2E test suites |
| `design/` | Design documents |

### 1.3 TrafficPolicy CRD

The `TrafficPolicy` is the primary policy CRD for HTTP traffic policies. Current features include:
- Transformation (request/response mutation)
- Rate limiting (local and global)
- CORS and CSRF protection
- Header modifiers
- Authentication (JWT, BasicAuth, APIKey, OAuth2, ExtAuth)
- Authorization (RBAC)
- URL rewriting
- Retry and timeout configuration
- Compression/decompression
- Buffer configuration

**File**: `api/v1alpha1/kgateway/traffic_policy_types.go` (611 lines)

### 1.4 Plugin Architecture

Each TrafficPolicy feature follows a consistent pattern:

1. **API Types** (`*_types.go` in `api/v1alpha1/kgateway/`)
   - Define CRD spec with kubebuilder validation markers

2. **IR (Intermediate Representation)** (`*.go` in plugins dir)
   - Struct implementing `PolicySubIR` interface
   - Translates API spec to near-Envoy proto format

3. **Constructor** (`constructor.go`)
   - Calls `construct*()` function for each policy feature

4. **Handler** (in `traffic_policy_plugin.go`)
   - `handle*()` method adds config to TypedFilterConfig
   - Tracks filters needed in filter chain

5. **HTTP Filters** (in `traffic_policy_plugin.go`)
   - `HttpFilters()` method returns staged filters for chain

6. **Merge** (`merge.go`)
   - `merge*()` function for policy merging behavior

### 1.5 Filter Stages

Defined in `pkg/pluginsdk/filters/stages.go`:

```go
const (
    FaultStage     WellKnownFilterStage = iota  // First stage - fault injection
    CorsStage
    WafStage
    AuthNStage      // Authentication
    AuthZStage      // Authorization  
    RateLimitStage
    AcceptedStage
    OutAuthStage
    RouteStage      // Last stage
)
```

**Important**: The `FaultStage` is already defined as the **first stage**, which aligns with Envoy's requirement that the fault filter must be inserted before other filters.

### 1.6 Envoy Integration

kgateway uses the `go-control-plane` library for Envoy protobuf types:
- `github.com/envoyproxy/go-control-plane/envoy` v1.36.1
- Fault injection filter: `envoy.extensions.filters.http.fault.v3.HTTPFault`

---

## 2. Requirements Analysis

### 2.1 Expected Outcomes (from LFX)

1. ✅ Create a design doc outlining the proposed API for fault injection
2. ⬜ Present at a community meeting
3. ⬜ Implement the fault injection plugin in kgateway
4. ⬜ Develop e2e tests to validate fault injection scenarios
5. ⬜ Write developer-facing documentation with examples
6. ⬜ Create blogs and tutorials
7. ⬜ Demo fault injection features at community meetings

### 2.2 Envoy Fault Injection Capabilities

From Envoy's fault filter documentation:

**Delay Faults**:
- `fixed_delay`: Fixed latency to inject
- `header_delay`: Allow client control via header (optional)
- `percentage`: Probability of injecting delay

**Abort Faults**:
- `http_status`: HTTP status code to return (200-599)
- `grpc_status`: gRPC status code (optional)
- `header_abort`: Allow client control via header (optional)
- `percentage`: Probability of aborting

**Additional Options**:
- `upstream_cluster`: Target specific upstream
- `headers`: Match specific request headers
- `max_active_faults`: Limit concurrent faults
- `downstream_nodes`: Target specific downstream hosts

### 2.3 Prior Art - Istio

Istio's VirtualService HTTPFaultInjection:

```yaml
spec:
  http:
  - fault:
      delay:
        percentage:
          value: 50.0
        fixedDelay: 5s
      abort:
        percentage:
          value: 10.0
        httpStatus: 503
```

---

## 3. Implementation Approach

### 3.1 Phase 1: API Design

**Location**: `api/v1alpha1/kgateway/traffic_policy_types.go`

Add new types:
- `FaultInjection` - top-level fault config
- `FaultInjectionDelay` - delay parameters
- `FaultInjectionAbort` - abort parameters

Add to `TrafficPolicySpec`:
```go
FaultInjection *FaultInjection `json:"faultInjection,omitempty"`
```

Run code generation:
```bash
make go-generate-apis
```

### 3.2 Phase 2: Plugin Implementation

**Files to create/modify**:

| File | Action |
|------|--------|
| `pkg/.../trafficpolicy/fault_injection.go` | **Create** - IR, constructor, handler |
| `pkg/.../trafficpolicy/fault_injection_test.go` | **Create** - Unit tests |
| `pkg/.../trafficpolicy/traffic_policy_plugin.go` | **Modify** - Add IR field, handlers |
| `pkg/.../trafficpolicy/constructor.go` | **Modify** - Call constructFaultInjection |
| `pkg/.../trafficpolicy/merge.go` | **Modify** - Add mergeFaultInjection |

### 3.3 Phase 3: Testing

**Unit Tests**:
- IR construction from API spec
- Equals() method
- Validate() method

**Translator Tests**:
- Add YAML inputs in `pkg/kgateway/translator/gateway/testutils/inputs/`
- Generate expected outputs with `REFRESH_GOLDEN=true`

**E2E Tests**:
- Create `test/e2e/features/fault_injection/`
- Test delay injection with timing verification
- Test abort injection with status code verification
- Test percentage sampling accuracy
- Test policy targeting and inheritance

### 3.4 Phase 4: Documentation

- User guide for fault injection
- Configuration reference
- Chaos engineering best practices
- Tutorial/blog post

---

## 4. Technical Details

### 4.1 Required Imports

```go
import (
    faultv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/fault/v3"
    commonv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/common/fault/v3"
    typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
    envoy_wellknown "github.com/envoyproxy/go-control-plane/pkg/wellknown"
)
```

### 4.2 Filter Well-Known Name

```go
const faultFilterName = envoy_wellknown.Fault // "envoy.filters.http.fault"
```

### 4.3 Per-Route Configuration

The fault filter supports per-route configuration via `typed_per_filter_config`. The plugin should:
1. Add HTTPFault config to `TypedFilterConfigMap`
2. Register a disabled fault filter in the filter chain
3. Enable the filter per-route via the typed config

---

## 5. Development Commands

```bash
# Generate API code after modifying types
make go-generate-apis

# Format code
make fmt-changed

# Run unit tests
make test TEST_PKG=./pkg/kgateway/extensions2/plugins/trafficpolicy

# Run translator tests
cd pkg/kgateway/translator/gateway
REFRESH_GOLDEN=true go test -run TestFaultInjection

# Run e2e tests
make e2e-test TEST_PKG=./test/e2e/features/fault_injection/...

# Full verification
make verify
make analyze
```

---

## 6. Next Steps

1. **Immediate**: Review and refine the design document
2. **Week 1**: Implement API types and run code generation
3. **Week 2**: Implement plugin (IR, constructor, handler)
4. **Week 3**: Write unit tests and translator tests
5. **Week 4-5**: Implement E2E tests
6. **Week 6**: Write documentation
7. **Week 7+**: Community presentation and iteration

---

## 7. Resources

- [AGENTS.md](/home/harshvir/kgateway/AGENTS.md) - Development guidelines
- [api/README.md](/home/harshvir/kgateway/api/README.md) - API conventions
- [design/template.md](/home/harshvir/kgateway/design/template.md) - Design doc template
- [Envoy Fault Filter Docs](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/fault_filter)
- [HTTPFault Proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/fault/v3/fault.proto)
