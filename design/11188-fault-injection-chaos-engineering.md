# EP-11188: Chaos Engineering / Fault Injection Support

- Issue: [#11188](https://github.com/kgateway-dev/kgateway/issues/11188)
- K8s Gateway API Issue: [kubernetes-sigs/gateway-api#3575](https://github.com/kubernetes-sigs/gateway-api/issues/3575)
- LFX Project: [kgateway Chaos Engineering Support](https://mentorship.lfx.linuxfoundation.org/project/b8acc432-094a-431a-877a-97f209893672)

## Background

Fault injection is a chaos engineering technique used to test the resiliency of microservices by intentionally introducing controlled failures. This allows platform operators and developers to proactively identify weaknesses before they become production incidents.

This project focuses on adding fault injection support in kgateway, enabling teams to:
- Introduce network latency to test timeout handling
- Inject HTTP errors to test error recovery mechanisms  
- Simulate service failures and overloads
- Validate circuit breaker configurations
- Test graceful degradation of services

### Prior Art

- **Istio**: Provides `HTTPFaultInjection` in VirtualService with delay and abort faults
- **Envoy**: Native `envoy.filters.http.fault` filter with HTTPFault configuration
- **Kubernetes Gateway API**: Issue [#3575](https://github.com/kubernetes-sigs/gateway-api/issues/3575) tracking standard API

## Motivation

Chaos engineering is a critical practice for building resilient distributed systems. Currently, kgateway users who want to perform fault injection testing must:
1. Deploy additional service mesh infrastructure (like Istio)
2. Use external chaos engineering tools
3. Modify application code to simulate failures

Adding native fault injection support to kgateway provides:
- **Lower barrier to entry**: No additional infrastructure needed
- **Consistent configuration model**: Uses familiar TrafficPolicy patterns
- **Kubernetes-native**: Works seamlessly with Gateway API resources
- **Envoy-powered**: Leverages battle-tested Envoy fault injection capabilities

## Goals

1. **Design a fault injection API** that integrates with existing `TrafficPolicy` CRD
2. **Implement the fault injection plugin** leveraging Envoy's `envoy.filters.http.fault` filter
3. **Support delay faults** with configurable fixed delays and percentage sampling
4. **Support abort faults** with configurable HTTP status codes and percentage sampling
5. **Provide granular targeting** at Gateway, HTTPRoute, and route-rule levels
6. **Create comprehensive e2e tests** to validate fault injection scenarios
7. **Write developer-facing documentation** with example configurations
8. **Create tutorials and blog posts** demonstrating chaos engineering use cases

## Non-Goals

1. **Network-level fault injection** (packet loss, bandwidth throttling) - out of scope for HTTP gateway
2. **Node/pod-level chaos** (killing pods, CPU stress) - use dedicated tools like Chaos Mesh
3. **gRPC-specific status codes** - may be added in future iteration
4. **Header-controlled fault injection** - may be added based on demand
5. **Rate-based fault injection** (first N requests) - can be considered later

## Implementation Details

### Configuration API

The fault injection configuration will be added as a new field in the `TrafficPolicySpec`:

```yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: chaos-test-policy
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: my-app-route
  faultInjection:
    # Delay fault - injects latency before forwarding
    delay:
      # Fixed duration of delay to inject
      fixedDelay: "5s"
      # Percentage of requests to apply delay (0-100)
      percentage: 50
    # Abort fault - returns an error without forwarding
    abort:
      # HTTP status code to return (200-599)
      httpStatus: 503
      # Percentage of requests to abort (0-100)
      percentage: 10
```

#### API Type Definitions

Add to `api/v1alpha1/kgateway/traffic_policy_types.go`:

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
    // +kubebuilder:validation:XValidation:rule="matches(self, '^([0-9]{1,5}(h|m|s|ms)){1,4}$')",message="invalid duration value"
    // +kubebuilder:validation:XValidation:rule="duration(self) >= duration('1ms') && duration(self) <= duration('1h')",message="delay must be between 1ms and 1h"
    FixedDelay metav1.Duration `json:"fixedDelay"`

    // Percentage of requests to apply the delay to.
    // Must be between 0 and 100 inclusive.
    // Defaults to 100 if not specified.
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
    // Must be between 0 and 100 inclusive.
    // Defaults to 100 if not specified.
    // +optional
    // +kubebuilder:validation:Minimum=0
    // +kubebuilder:validation:Maximum=100
    // +kubebuilder:default=100
    Percentage *int32 `json:"percentage,omitempty"`
}
```

Update `TrafficPolicySpec` to include:

```go
type TrafficPolicySpec struct {
    // ... existing fields ...

    // FaultInjection specifies fault injection configuration for chaos engineering testing.
    // When set, faults can be injected into matching requests to test system resilience.
    // NOTE: This field is only honored for HTTPRoute targets.
    // +optional
    FaultInjection *FaultInjection `json:"faultInjection,omitempty"`
}
```

### Plugin Implementation

#### File Structure

Create new files in `pkg/kgateway/extensions2/plugins/trafficpolicy/`:

```
pkg/kgateway/extensions2/plugins/trafficpolicy/
├── fault_injection.go       # IR definition, translate CRD -> Envoy protos
├── fault_injection_test.go  # Unit tests
```

#### IR Definition (`fault_injection.go`)

```go
package trafficpolicy

import (
    "time"

    faultv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/fault/v3"
    commonv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/common/fault/v3"
    typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
    envoy_wellknown "github.com/envoyproxy/go-control-plane/pkg/wellknown"
    "google.golang.org/protobuf/proto"
    "google.golang.org/protobuf/types/known/durationpb"

    "github.com/kgateway-dev/kgateway/v2/api/v1alpha1/kgateway"
    "github.com/kgateway-dev/kgateway/v2/pkg/pluginsdk/ir"
)

const (
    faultInjectionFilterName = "envoy.filters.http.fault"
)

// faultInjectionIR is the intermediate representation for fault injection policy
type faultInjectionIR struct {
    // config is the Envoy HTTPFault per-route configuration
    config *faultv3.HTTPFault
    // disabled indicates the filter should be disabled
    disabled bool
}

var _ PolicySubIR = &faultInjectionIR{}

func (f *faultInjectionIR) Equals(other PolicySubIR) bool {
    otherFault, ok := other.(*faultInjectionIR)
    if !ok {
        return false
    }
    if f == nil || otherFault == nil {
        return f == nil && otherFault == nil
    }
    if f.disabled != otherFault.disabled {
        return false
    }
    return proto.Equal(f.config, otherFault.config)
}

func (f *faultInjectionIR) Validate() error {
    if f == nil || f.config == nil {
        return nil
    }
    return f.config.Validate()
}

// constructFaultInjection translates the TrafficPolicy FaultInjection spec to IR
func constructFaultInjection(in *kgateway.TrafficPolicy, out *trafficPolicySpecIr) {
    spec := in.Spec.FaultInjection
    if spec == nil {
        return
    }

    // Handle disable case
    if spec.Disable != nil {
        out.faultInjection = &faultInjectionIR{disabled: true}
        return
    }

    httpFault := &faultv3.HTTPFault{}

    // Configure delay fault
    if spec.Delay != nil {
        percentage := int32(100)
        if spec.Delay.Percentage != nil {
            percentage = *spec.Delay.Percentage
        }

        httpFault.Delay = &commonv3.FaultDelay{
            FaultDelaySecifier: &commonv3.FaultDelay_FixedDelay{
                FixedDelay: durationpb.New(spec.Delay.FixedDelay.Duration),
            },
            Percentage: &typev3.FractionalPercent{
                Numerator:   uint32(percentage),
                Denominator: typev3.FractionalPercent_HUNDRED,
            },
        }
    }

    // Configure abort fault
    if spec.Abort != nil {
        percentage := int32(100)
        if spec.Abort.Percentage != nil {
            percentage = *spec.Abort.Percentage
        }

        httpFault.Abort = &faultv3.FaultAbort{
            ErrorType: &faultv3.FaultAbort_HttpStatus{
                HttpStatus: uint32(spec.Abort.HTTPStatus),
            },
            Percentage: &typev3.FractionalPercent{
                Numerator:   uint32(percentage),
                Denominator: typev3.FractionalPercent_HUNDRED,
            },
        }
    }

    out.faultInjection = &faultInjectionIR{config: httpFault}
}

// handleFaultInjection applies the fault injection configuration to the typed filter config
func (p *trafficPolicyPluginGwPass) handleFaultInjection(
    fcn string,
    pCtxTypedFilterConfig *ir.TypedFilterConfigMap,
    faultInjection *faultInjectionIR,
) {
    if faultInjection == nil {
        return
    }

    // Handle disable case
    if faultInjection.disabled {
        pCtxTypedFilterConfig.AddTypedConfig(envoy_wellknown.Fault, DisableFilterPerRoute())
        return
    }

    if faultInjection.config == nil {
        return
    }

    // Add the HTTPFault configuration to typed_per_filter_config
    pCtxTypedFilterConfig.AddTypedConfig(envoy_wellknown.Fault, faultInjection.config)

    // Ensure the fault injection filter is in the filter chain
    if p.faultInjectionInChain == nil {
        p.faultInjectionInChain = make(map[string]*faultv3.HTTPFault)
    }
    if _, ok := p.faultInjectionInChain[fcn]; !ok {
        // Add an empty/default fault filter to the chain
        // Per-route config will override the specific behavior
        p.faultInjectionInChain[fcn] = &faultv3.HTTPFault{}
    }
}
```

### Integration Points

#### 1. Update `trafficPolicySpecIr` struct

In `traffic_policy_plugin.go`:

```go
type trafficPolicySpecIr struct {
    // ... existing fields ...
    faultInjection *faultInjectionIR
}
```

#### 2. Update `Equals` method

```go
func (d *TrafficPolicy) Equals(in any) bool {
    // ... existing comparisons ...
    if !d.spec.faultInjection.Equals(d2.spec.faultInjection) {
        return false
    }
    return true
}
```

#### 3. Update `Validate` method

```go
func (p *TrafficPolicy) Validate() error {
    // ... existing validators ...
    validators = append(validators, p.spec.faultInjection.Validate)
    // ...
}
```

#### 4. Update `trafficPolicyPluginGwPass` struct

```go
type trafficPolicyPluginGwPass struct {
    // ... existing fields ...
    faultInjectionInChain map[string]*faultv3.HTTPFault
}
```

#### 5. Update `handlePolicies` method

```go
func (p *trafficPolicyPluginGwPass) handlePolicies(
    fcn string,
    typedFilterConfig *ir.TypedFilterConfigMap,
    spec trafficPolicySpecIr,
) {
    // ... existing handlers ...
    p.handleFaultInjection(fcn, typedFilterConfig, spec.faultInjection)
}
```

#### 6. Update `HttpFilters` method

Add fault injection filter to the filter chain (must be first per Envoy requirements):

```go
func (p *trafficPolicyPluginGwPass) HttpFilters(_ ir.HttpFiltersContext, fcc ir.FilterChainCommon) ([]filters.StagedHttpFilter, error) {
    stagedFilters := []filters.StagedHttpFilter{}

    // Add fault injection filter first (Envoy requirement)
    // The filter must be inserted before any other filter, including the router filter
    if f := p.faultInjectionInChain[fcc.FilterChainName]; f != nil {
        filter := filters.MustNewStagedFilter(
            envoy_wellknown.Fault,
            f,
            filters.DuringStage(filters.FaultStage),
        )
        filter.Filter.Disabled = true
        stagedFilters = append(stagedFilters, filter)
    }

    // ... existing filter additions ...
    return stagedFilters, nil
}
```

#### 7. Update Constructor

In `constructor.go`:

```go
func (c *TrafficPolicyConstructor) ConstructIR(
    krtctx krt.HandlerContext,
    policyCR *kgateway.TrafficPolicy,
) (*TrafficPolicy, []error) {
    // ... existing constructions ...
    
    // Construct fault injection specific IR
    constructFaultInjection(policyCR, &outSpec)
    
    // ...
}
```

#### 8. Update Merge Functions

In `merge.go`:

```go
func MergeTrafficPolicies(...) {
    mergeFuncs := []func(...){
        // ... existing merge functions ...
        mergeFaultInjection,
    }
    // ...
}

func mergeFaultInjection(
    p1, p2 *TrafficPolicy,
    p2Ref *ir.AttachedPolicyRef,
    p2MergeOrigins ir.MergeOrigins,
    opts policy.MergeOptions,
    mergeOrigins ir.MergeOrigins,
    _ TrafficPolicyMergeOpts,
) {
    accessor := fieldAccessor[faultInjectionIR]{
        Get: func(spec *trafficPolicySpecIr) *faultInjectionIR { return spec.faultInjection },
        Set: func(spec *trafficPolicySpecIr, val *faultInjectionIR) { spec.faultInjection = val },
    }
    defaultMerge(p1, p2, p2Ref, p2MergeOrigins, opts, mergeOrigins, accessor, "faultInjection")
}
```

### Test Plan

#### Unit Tests

Create `pkg/kgateway/extensions2/plugins/trafficpolicy/fault_injection_test.go`:

```go
func TestConstructFaultInjection(t *testing.T) {
    tests := []struct {
        name     string
        input    *kgateway.FaultInjection
        expected *faultInjectionIR
    }{
        {
            name:     "nil input",
            input:    nil,
            expected: nil,
        },
        {
            name: "delay only",
            input: &kgateway.FaultInjection{
                Delay: &kgateway.FaultInjectionDelay{
                    FixedDelay: metav1.Duration{Duration: 5 * time.Second},
                    Percentage: ptr.To(int32(50)),
                },
            },
            // ... validate expected IR
        },
        {
            name: "abort only",
            input: &kgateway.FaultInjection{
                Abort: &kgateway.FaultInjectionAbort{
                    HTTPStatus: 503,
                    Percentage: ptr.To(int32(25)),
                },
            },
            // ... validate expected IR
        },
        {
            name: "delay and abort",
            input: &kgateway.FaultInjection{
                Delay: &kgateway.FaultInjectionDelay{
                    FixedDelay: metav1.Duration{Duration: 1 * time.Second},
                },
                Abort: &kgateway.FaultInjectionAbort{
                    HTTPStatus: 500,
                    Percentage: ptr.To(int32(10)),
                },
            },
            // ... validate expected IR
        },
        {
            name: "disable",
            input: &kgateway.FaultInjection{
                Disable: &shared.PolicyDisable{},
            },
            expected: &faultInjectionIR{disabled: true},
        },
    }
    // ... test implementation
}

func TestFaultInjectionIR_Equals(t *testing.T) {
    // ... equality tests
}

func TestFaultInjectionIR_Validate(t *testing.T) {
    // ... validation tests
}
```

#### Gateway Translator Tests

Add YAML test cases in `pkg/kgateway/translator/gateway/testutils/inputs/`:

```yaml
# fault_injection_delay.yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-policy
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: test-route
  faultInjection:
    delay:
      fixedDelay: "2s"
      percentage: 50
```

```yaml
# fault_injection_abort.yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: abort-policy
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: test-route
  faultInjection:
    abort:
      httpStatus: 503
      percentage: 25
```

#### E2E Tests

Create `test/e2e/features/fault_injection/`:

```
test/e2e/features/fault_injection/
├── suite.go           # Test suite registration
├── delay_test.go      # Delay fault injection tests
├── abort_test.go      # Abort fault injection tests
├── combined_test.go   # Combined delay + abort tests
├── testdata/
│   ├── gateway.yaml
│   ├── httproute.yaml
│   ├── delay_policy.yaml
│   ├── abort_policy.yaml
│   └── combined_policy.yaml
```

E2E test scenarios:
1. **Delay injection**: Verify requests are delayed by the specified duration
2. **Abort injection**: Verify requests return the configured status code
3. **Percentage sampling**: Verify approximately correct percentage of requests are affected
4. **Combined faults**: Verify both delay and abort work together
5. **Policy targeting**: Verify faults apply only to targeted routes
6. **Policy disable**: Verify child policies can disable parent fault injection

### Documentation

#### User Guide

Create documentation explaining:
1. What is fault injection and when to use it
2. Configuration reference for delay and abort faults
3. Best practices for chaos engineering testing
4. Common use cases (timeout testing, circuit breaker validation, etc.)

Example documentation structure:
```
docs/content/guides/chaos-engineering/
├── _index.md                 # Overview
├── fault-injection.md        # Detailed configuration guide
├── use-cases.md              # Common scenarios
└── best-practices.md         # Safety and operational guidelines
```

#### Blog Post/Tutorial

Create a tutorial demonstrating:
1. Setting up a sample application
2. Configuring fault injection policies
3. Observing fault injection in action
4. Validating application resilience

### Reporting

Status reporting follows the existing TrafficPolicy status pattern. Errors in fault injection configuration will be reported through the standard `PolicyStatus` mechanism with appropriate conditions.

## Alternatives

### Alternative 1: Separate FaultInjectionPolicy CRD

Instead of adding to TrafficPolicy, create a dedicated `FaultInjectionPolicy` CRD.

**Pros:**
- Cleaner separation of concerns
- Could align better with future Gateway API standard

**Cons:**
- Additional CRD to manage
- Inconsistent with current kgateway policy model
- Increases cognitive load for users

**Decision:** Add to TrafficPolicy for consistency with existing policies (CORS, rate limiting, etc.)

### Alternative 2: Header-Based Control

Allow fault injection parameters to be specified via HTTP headers at runtime.

**Pros:**
- More dynamic control
- Useful for testing specific requests

**Cons:**
- Security concerns (requires careful header filtering)
- More complex implementation
- Can be added later as an enhancement

**Decision:** Defer to future iteration

## Open Questions

1. **Should we support gRPC status codes?**
   - Envoy supports this via `grpc_status` field
   - Could be added in future iteration

2. **Should we expose `max_active_faults` configuration?**
   - Limits concurrent faults to prevent overwhelming the system
   - May be useful for production safety

3. **Should fault injection be restricted by RBAC?**
   - Chaos engineering can be dangerous in production
   - Consider adding annotation-based restrictions

4. **Alignment with Gateway API GEP (Gateway Enhancement Proposal)?**
   - Issue #3575 is still open in k8s gateway API
   - Our implementation should be designed to be compatible with future standards

## Implementation Timeline

### Phase 1: Core Implementation (Week 1-3)
- [ ] API type definitions
- [ ] IR and constructor implementation  
- [ ] Handler integration
- [ ] Merge function
- [ ] Unit tests

### Phase 2: Integration (Week 4-5)
- [ ] Gateway translator tests
- [ ] E2E test suite
- [ ] CI integration

### Phase 3: Documentation (Week 6)
- [ ] User documentation
- [ ] Example configurations
- [ ] Blog post/tutorial

### Phase 4: Community (Week 7+)
- [ ] Present design at community meeting
- [ ] Gather feedback and iterate
- [ ] Demo at community meeting

## References

- [Envoy Fault Injection Filter](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/fault_filter)
- [Envoy HTTPFault Proto](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/fault/v3/fault.proto)
- [Istio HTTPFaultInjection](https://istio.io/latest/docs/reference/config/networking/virtual-service/#HTTPFaultInjection)
- [Gateway API Issue #3575](https://github.com/kubernetes-sigs/gateway-api/issues/3575)
- [kgateway Issue #11188](https://github.com/kgateway-dev/kgateway/issues/11188)
