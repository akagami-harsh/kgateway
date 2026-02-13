package trafficpolicy

import (
	commonv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/common/fault/v3"
	faultv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/fault/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	envoy_wellknown "github.com/envoyproxy/go-control-plane/pkg/wellknown"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/kgateway-dev/kgateway/v2/api/v1alpha1/kgateway"
	"github.com/kgateway-dev/kgateway/v2/pkg/pluginsdk/ir"
)

const (
	faultInjectionFilterName = envoy_wellknown.Fault // "envoy.filters.http.fault"
)

// faultInjectionIR is the intermediate representation for fault injection policy.
// It holds the translated Envoy HTTPFault configuration.
type faultInjectionIR struct {
	// config is the Envoy HTTPFault per-route configuration
	config *faultv3.HTTPFault
	// disabled indicates the filter should be disabled at this level
	disabled bool
}

var _ PolicySubIR = &faultInjectionIR{}

// Equals compares this fault injection IR with another for equality.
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

// Validate performs PGV validation on the fault injection configuration.
func (f *faultInjectionIR) Validate() error {
	if f == nil || f.config == nil {
		return nil
	}
	return f.config.Validate()
}

// constructFaultInjection translates the TrafficPolicy FaultInjection spec to IR.
// This is called during the policy construction phase to convert the CRD spec
// into an intermediate representation close to Envoy protos.
func constructFaultInjection(in *kgateway.TrafficPolicy, out *trafficPolicySpecIr) {
	spec := in.Spec.FaultInjection
	if spec == nil {
		return
	}

	// Handle disable case - this allows child policies to disable fault injection
	// that was configured at a parent level (e.g., route disabling gateway-level faults)
	if spec.Disable != nil {
		out.faultInjection = &faultInjectionIR{disabled: true}
		return
	}

	httpFault := &faultv3.HTTPFault{}

	// Configure delay fault injection
	// Delay faults introduce latency before forwarding requests upstream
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

	// Configure abort fault injection
	// Abort faults return an error response without forwarding to upstream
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

// handleFaultInjection applies the fault injection configuration to the typed filter config.
// This is called during the translation pass to add the per-route or per-vhost configuration.
func (p *trafficPolicyPluginGwPass) handleFaultInjection(
	fcn string,
	pCtxTypedFilterConfig *ir.TypedFilterConfigMap,
	faultInjection *faultInjectionIR,
) {
	if faultInjection == nil {
		return
	}

	// Handle disable case - adds a disabled filter config to override parent configuration
	if faultInjection.disabled {
		pCtxTypedFilterConfig.AddTypedConfig(faultInjectionFilterName, DisableFilterPerRoute())
		return
	}

	if faultInjection.config == nil {
		return
	}

	// Add the HTTPFault configuration to typed_per_filter_config
	// This will be used by Envoy to apply fault injection at the route/vhost level
	pCtxTypedFilterConfig.AddTypedConfig(faultInjectionFilterName, faultInjection.config)

	// Ensure the fault injection filter is registered in the filter chain for this listener.
	// The filter is added as disabled by default - per-route/vhost config enables it.
	if p.faultInjectionInChain == nil {
		p.faultInjectionInChain = make(map[string]*faultv3.HTTPFault)
	}
	if _, ok := p.faultInjectionInChain[fcn]; !ok {
		// Add an empty fault filter to the chain
		// The actual behavior is configured via typed_per_filter_config at route level
		p.faultInjectionInChain[fcn] = &faultv3.HTTPFault{}
	}
}
