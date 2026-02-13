# Chaos Engineering / Fault Injection Support for kgateway

**Author:** Devesh Chouhan
**Date:** 2026-02-09
**Issue:** [#11188](https://github.com/kgateway-dev/kgateway/issues/11188)

---

## Summary

This proposal introduces **Chaos Engineering / Fault Injection** capabilities to kgateway, enabling users to intentionally inject faults (delays, aborts) into HTTP traffic for resilience testing and chaos engineering purposes.

---

## Motivation

### Problem Statement

Modern distributed systems require rigorous resilience testing to ensure they can handle failures gracefully. Currently, kgateway users lack a native way to:

1. **Test timeout configurations** - Verify that services correctly handle slow upstream responses
2. **Validate error handling** - Ensure applications gracefully handle HTTP error responses
3. **Simulate partial failures** - Test behavior when a percentage of requests fail
4. **Perform chaos engineering** - Intentionally introduce faults to discover system weaknesses

### Goals

1. Allow users to inject **fixed delays** into HTTP requests with configurable duration and percentage
2. Allow users to inject **abort responses** with configurable HTTP status codes and percentage
3. Support **policy inheritance** - apply fault injection at Gateway level, override at Route level
4. Leverage **Envoy's native fault injection filter** for high performance and reliability
5. Provide a **Kubernetes-native API** consistent with kgateway's TrafficPolicy CRD

### Non-Goals

1. **Header-based fault control** - Allowing clients to control faults via headers (security concern - see [Open Questions](#open-questions))
2. **gRPC status codes** - Initial implementation focuses on HTTP; gRPC can be added later
3. **Response body modification** - Only status codes are controlled for aborts
4. **Complex fault patterns** - Random delays, cascading failures, etc.

---

## Design Details

### API Design

Fault injection is added as a new field within the existing `TrafficPolicy` CRD, following kgateway's extensible policy model.

#### TrafficPolicySpec Addition

```go
type TrafficPolicySpec struct {
    // ... existing fields ...

    // FaultInjection defines fault injection configuration for chaos engineering.
    // +optional
    FaultInjection *FaultInjection `json:"faultInjection,omitempty"`
}
```

#### FaultInjection Types

```go
// FaultInjection defines fault injection configuration for chaos engineering.
// It allows injecting delays and/or aborts into HTTP requests.
// +kubebuilder:validation:AtLeastOneOf=delay;abort
type FaultInjection struct {
    // Delay specifies a delay to inject before forwarding the request.
    // +optional
    Delay *FaultInjectionDelay `json:"delay,omitempty"`

    // Abort specifies an abort to return instead of forwarding the request.
    // +optional
    Abort *FaultInjectionAbort `json:"abort,omitempty"`

    // Disable the fault injection filter.
    // Can be used to disable fault injection policies applied at a higher level.
    // +optional
    Disable *shared.PolicyDisable `json:"disable,omitempty"`
}

// FaultInjectionDelay specifies delay fault injection parameters.
type FaultInjectionDelay struct {
    // FixedDelay is the duration to delay the request.
    // +required
    // +kubebuilder:validation:XValidation:rule="matches(self, '^([0-9]{1,5}(h|m|s|ms)){1,4}$')"
    // +kubebuilder:validation:XValidation:rule="duration(self) >= duration('1ms') && duration(self) <= duration('1h')"
    FixedDelay metav1.Duration `json:"fixedDelay"`

    // Percentage of requests to apply the delay to.
    // Must be between 0 and 100 inclusive. Defaults to 100.
    // +optional
    // +kubebuilder:validation:Minimum=0
    // +kubebuilder:validation:Maximum=100
    // +kubebuilder:default=100
    Percentage *int32 `json:"percentage,omitempty"`
}

// FaultInjectionAbort specifies abort fault injection parameters.
type FaultInjectionAbort struct {
    // HTTPStatus is the HTTP status code to return to the caller.
    // Must be a valid HTTP status code (200-599).
    // +required
    // +kubebuilder:validation:Minimum=200
    // +kubebuilder:validation:Maximum=599
    HTTPStatus int32 `json:"httpStatus"`

    // Percentage of requests to abort.
    // Must be between 0 and 100 inclusive. Defaults to 100.
    // +optional
    // +kubebuilder:validation:Minimum=0
    // +kubebuilder:validation:Maximum=100
    // +kubebuilder:default=100
    Percentage *int32 `json:"percentage,omitempty"`
}
```

### Example Usage

#### Delay Injection (50% of requests, 2 second delay)

```yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-test
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: my-app-route
  faultInjection:
    delay:
      fixedDelay: "2s"
      percentage: 50
```

#### Abort Injection (10% of requests, return 503)

```yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: abort-test
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: my-app-route
  faultInjection:
    abort:
      httpStatus: 503
      percentage: 10
```

#### Combined Delay and Abort

```yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: chaos-test
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: my-app-route
  faultInjection:
    delay:
      fixedDelay: "1s"
      percentage: 30
    abort:
      httpStatus: 500
      percentage: 5
```

#### Policy Inheritance with Override

```yaml
# Gateway-level policy (applies to all routes)
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: gateway-chaos
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: my-gateway
  faultInjection:
    delay:
      fixedDelay: "500ms"
      percentage: 20
---
# Route-level override (disables for health checks)
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: health-no-chaos
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: health-check-route
  faultInjection:
    disable: {}
```

---

## Implementation

### Theoretical Foundation

#### How Envoy Fault Injection Works

Envoy's fault injection filter (`envoy.filters.http.fault`) is a mature, production-tested component that operates in the HTTP filter chain. Here's how it processes requests:

```
           Request Flow with Fault Injection
           ─────────────────────────────────

    Client Request
         │
         ▼
┌─────────────────────┐
│  Fault Filter       │ ◄── Checks if fault should be injected
│  (FaultStage)       │     based on percentage sampling
└─────────────────────┘
         │
    ┌────┴────┐
    │         │
    ▼         ▼
 [Delay?]  [Abort?]
    │         │
    │    Return error ──► Client receives configured HTTP status
    │    (if abort)
    │
    ▼
 Sleep for configured duration (if delay)
    │
    ▼
┌─────────────────────┐
│  Other Filters      │ ◄── CORS, Auth, Rate Limit, etc.
└─────────────────────┘
         │
         ▼
┌─────────────────────┐
│  Upstream Service   │
└─────────────────────┘
```

**Key Concepts:**

1. **Percentage Sampling**: Uses Envoy's `FractionalPercent` proto to determine if a fault should be injected. For example, 50% means roughly half of all requests will be affected.

2. **Filter Ordering**: The fault filter MUST be placed first in the filter chain (at `FaultStage`) so it can inject delays before any other processing occurs.

3. **Per-Route Configuration**: Faults are configured via `typed_per_filter_config` on routes/virtual hosts, allowing different policies for different endpoints.

#### kgateway Plugin Architecture

kgateway uses a plugin-based architecture where policies are translated through multiple phases:

```
Phase 1: Policy → IR (Intermediate Representation)
─────────────────────────────────────────────────
TrafficPolicy CRD watches trigger constructFaultInjection()
which converts the Kubernetes API types to IR (close to Envoy protos).
This happens ONCE per policy change.

Phase 2: IR Attachment
────────────────────────
Core kgateway attaches policies to routes via targetRefs.
Multiple policies may be merged using mergeFaultInjection().

Phase 3: IR → xDS
────────────────────────
During translation, handleFaultInjection() converts IR to
Envoy's typed_per_filter_config for the HTTPFault filter.
```

### Architecture Diagram

```
┌─────────────────────────────────────────────────────────────────┐
│                        TrafficPolicy CRD                        │
│                     (FaultInjection field)                      │
└─────────────────────────────────────────────────────────────────┘
                                 │
                                 ▼
┌─────────────────────────────────────────────────────────────────┐
│                   constructFaultInjection()                     │
│              Translates CRD spec → faultInjectionIR             │
│                                                                 │
│  Input: kgateway.FaultInjection (K8s API type)                  │
│  Output: faultInjectionIR (contains envoy HTTPFault proto)      │
└─────────────────────────────────────────────────────────────────┘
                                 │
                                 ▼
┌─────────────────────────────────────────────────────────────────┐
│                    handleFaultInjection()                       │
│           Applies IR to Envoy typed_per_filter_config           │
│                                                                 │
│  - Adds HTTPFault to route's typed_per_filter_config            │
│  - Registers filter in faultInjectionInChain map                │
│  - Handles disable case for policy overrides                    │
└─────────────────────────────────────────────────────────────────┘
                                 │
                                 ▼
┌─────────────────────────────────────────────────────────────────┐
│                    Envoy HTTPFault Filter                       │
│              (envoy.filters.http.fault at FaultStage)           │
│                                                                 │
│  - Disabled by default (global filter)                          │
│  - Enabled per-route via typed_per_filter_config                │
│  - Executes BEFORE all other HTTP filters                       │
└─────────────────────────────────────────────────────────────────┘
```

### Key Components

| Component | File | Description |
|-----------|------|-------------|
| API Types | `api/v1alpha1/kgateway/traffic_policy_types.go` | FaultInjection, FaultInjectionDelay, FaultInjectionAbort |
| IR & Handler | `pkg/kgateway/extensions2/plugins/trafficpolicy/fault_injection.go` | IR definition, constructor, handler |
| Plugin Integration | `pkg/kgateway/extensions2/plugins/trafficpolicy/traffic_policy_plugin.go` | Integration with plugin lifecycle |
| Merge Logic | `pkg/kgateway/extensions2/plugins/trafficpolicy/merge.go` | Policy inheritance merging |
| Constructor | `pkg/kgateway/extensions2/plugins/trafficpolicy/constructor.go` | IR construction call |

### Implementation Details

#### 1. Intermediate Representation (IR)

```go
// faultInjectionIR is the intermediate representation for fault injection policy.
type faultInjectionIR struct {
    // config is the Envoy HTTPFault per-route configuration
    config *faultv3.HTTPFault
    // disabled indicates the filter should be disabled at this level
    disabled bool
}
```

The IR:
- Implements `PolicySubIR` interface (Equals, Validate methods)
- Stores pre-computed Envoy proto for efficient translation
- Supports the `disabled` flag for policy override scenarios

#### 2. Constructor Function

The `constructFaultInjection()` function translates the Kubernetes API types to IR:
- Converts `metav1.Duration` to protobuf `durationpb.Duration`
- Sets default percentage to 100 if not specified
- Creates Envoy's `FaultDelay` and `FaultAbort` protos

#### 3. Handler Function

The `handleFaultInjection()` function:
- Adds the HTTPFault config to `typed_per_filter_config`
- Registers the filter in `faultInjectionInChain` map (triggers filter creation)
- Handles the `disabled` case by adding a disabled filter config

#### 4. Filter Chain Integration

In `HttpFilters()`:
- The fault injection filter is added at `FaultStage` (first position)
- Filter is created as disabled by default
- Per-route configs enable the filter where needed

### Envoy Integration

- Uses Envoy's native `envoy.filters.http.fault` filter
- Filter is placed at `FaultStage` (first in filter chain per Envoy requirements)
- Per-route configuration via `typed_per_filter_config`
- Filter is disabled by default and enabled per-route/vhost

---

## Testing

### Unit Tests

Located in `fault_injection_test.go`:

| Test | Description |
|------|-------------|
| `TestConstructFaultInjection` | Tests translation of API types to IR |
| `TestFaultInjectionIR_Equals` | Tests IR equality comparison |
| `TestFaultInjectionIR_Validate` | Tests IR validation |

### E2E Test Approach

To validate the fault injection feature end-to-end, follow these steps:

#### Prerequisites

1. A Kubernetes cluster with kgateway installed
2. Gateway API CRDs installed
3. A sample backend service (any HTTP service will work)

#### Test Setup

First, deploy a simple test environment:

```yaml
# 1. Create a GatewayClass (tells kgateway to manage Gateways)
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: kgateway
spec:
  controllerName: kgateway.dev/kgateway

---
# 2. Create a Gateway (the entry point for traffic)
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: test-gateway
  namespace: default
spec:
  gatewayClassName: kgateway
  listeners:
  - name: http
    port: 8080
    protocol: HTTP

---
# 3. Deploy a simple backend (any echo service works)
apiVersion: apps/v1
kind: Deployment
metadata:
  name: echo-server
  namespace: default
spec:
  replicas: 1
  selector:
    matchLabels:
      app: echo-server
  template:
    metadata:
      labels:
        app: echo-server
    spec:
      containers:
      - name: echo
        image: hashicorp/http-echo
        args: ["-text=Hello from echo server"]
        ports:
        - containerPort: 5678

---
apiVersion: v1
kind: Service
metadata:
  name: echo-server
  namespace: default
spec:
  selector:
    app: echo-server
  ports:
  - port: 8000
    targetPort: 5678

---
# 4. Create an HTTPRoute (routes traffic to the backend)
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: echo-route
  namespace: default
spec:
  parentRefs:
  - name: test-gateway
  rules:
  - matches:
    - path:
        type: PathPrefix
        value: /
    backendRefs:
    - name: echo-server
      port: 8000
```

#### Test Case 1: Delay Injection

```yaml
# Apply a TrafficPolicy with 3-second delay
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-test
  namespace: default
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: echo-route
  faultInjection:
    delay:
      fixedDelay: "3s"
      percentage: 100
```

**Verification:**

```bash
# Get the Gateway's service (kgateway creates a Service for each Gateway)
kubectl get svc -n default

# From inside the cluster (using a curl pod):
kubectl run curl-test --image=curlimages/curl --rm -it -- \
  sh -c 'time curl -s http://test-gateway.default.svc:8080/'

# Expected output:
# HTTP Status: 200
# real    0m 3.0Xs
```

---

## Alternatives Considered

### HTTPRoute Filter Extension

**Rejected:** Gateway API doesn't have a standard fault injection extension yet (see [kubernetes-sigs/gateway-api#3575](https://github.com/kubernetes-sigs/gateway-api/issues/3575)).

---

## Future Enhancements

1. **Header-based control** - Allow specific headers to trigger faults (with opt-in)
2. **gRPC status codes** - Support gRPC-specific error codes
3. **Rate limiting integration** - Combine with rate limits for more realistic chaos
4. **Observability** - Metrics for fault injection (count, duration)
5. **Upstream Gateway API** - Contribute to [kubernetes-sigs/gateway-api#3575](https://github.com/kubernetes-sigs/gateway-api/issues/3575)

---

## Project Timeline

| Phase | Duration | Tasks |
|-------|----------|-------|
| **Phase 1: Research & Design** | Week 1 | Analyze kgateway architecture, study Envoy fault filter, design API |
| **Phase 2: API Implementation** | Week 2 | Add types to TrafficPolicy, run code generation, update CRDs |
| **Phase 3: Plugin Implementation** | Week 2-4 | Implement IR, constructor, handler, merge function |
| **Phase 4: Unit Testing** | Week 4-5 | Write unit tests for all new code |
| **Phase 5: Integration Testing** | Week 5-7 | E2E tests, manual verification on kind cluster |
| **Phase 6: Documentation** | Week 7-8 | User guide, examples, proposal document |
| **Phase 7: Code Review & Refinement** | Week 8-9 | Address review feedback, polish code |
| **Phase 8: Merge & Release** | Week 9-10 | Final review, merge to main |

### Estimated Total Duration: 10 weeks

---

## References

- [Envoy Fault Injection Filter](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/fault_filter)
- [Gateway API Fault Injection Issue #3575](https://github.com/kubernetes-sigs/gateway-api/issues/3575)
- [kgateway TrafficPolicy Documentation](https://kgateway.dev/docs/about/policies/trafficpolicy/)
- [Chaos Engineering Principles](https://principlesofchaos.org/)
- [Netflix Chaos Monkey](https://netflix.github.io/chaosmonkey/)
