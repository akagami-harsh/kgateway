package trafficpolicy

import (
	"testing"
	"time"

	commonv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/common/fault/v3"
	faultv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/fault/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/kgateway-dev/kgateway/v2/api/v1alpha1/kgateway"
	"github.com/kgateway-dev/kgateway/v2/api/v1alpha1/shared"
)

func TestConstructFaultInjection(t *testing.T) {
	tests := []struct {
		name     string
		input    *kgateway.FaultInjection
		validate func(t *testing.T, out *trafficPolicySpecIr)
	}{
		{
			name:  "nil input produces nil output",
			input: nil,
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				assert.Nil(t, out.faultInjection)
			},
		},
		{
			name: "delay only with default percentage",
			input: &kgateway.FaultInjection{
				Delay: &kgateway.FaultInjectionDelay{
					FixedDelay: metav1.Duration{Duration: 5 * time.Second},
				},
			},
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				require.NotNil(t, out.faultInjection)
				require.NotNil(t, out.faultInjection.config)
				assert.False(t, out.faultInjection.disabled)

				// Check delay configuration
				require.NotNil(t, out.faultInjection.config.Delay)
				fixedDelay := out.faultInjection.config.Delay.GetFixedDelay()
				require.NotNil(t, fixedDelay)
				assert.Equal(t, int64(5), fixedDelay.Seconds)

				// Check percentage defaults to 100
				require.NotNil(t, out.faultInjection.config.Delay.Percentage)
				assert.Equal(t, uint32(100), out.faultInjection.config.Delay.Percentage.Numerator)
				assert.Equal(t, typev3.FractionalPercent_HUNDRED, out.faultInjection.config.Delay.Percentage.Denominator)

				// No abort should be set
				assert.Nil(t, out.faultInjection.config.Abort)
			},
		},
		{
			name: "delay with custom percentage",
			input: &kgateway.FaultInjection{
				Delay: &kgateway.FaultInjectionDelay{
					FixedDelay: metav1.Duration{Duration: 2 * time.Second},
					Percentage: ptr.To(int32(50)),
				},
			},
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				require.NotNil(t, out.faultInjection)
				require.NotNil(t, out.faultInjection.config.Delay)
				assert.Equal(t, uint32(50), out.faultInjection.config.Delay.Percentage.Numerator)
			},
		},
		{
			name: "abort only with default percentage",
			input: &kgateway.FaultInjection{
				Abort: &kgateway.FaultInjectionAbort{
					HTTPStatus: 503,
				},
			},
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				require.NotNil(t, out.faultInjection)
				require.NotNil(t, out.faultInjection.config)
				assert.False(t, out.faultInjection.disabled)

				// Check abort configuration
				require.NotNil(t, out.faultInjection.config.Abort)
				httpStatus := out.faultInjection.config.Abort.GetHttpStatus()
				assert.Equal(t, uint32(503), httpStatus)

				// Check percentage defaults to 100
				require.NotNil(t, out.faultInjection.config.Abort.Percentage)
				assert.Equal(t, uint32(100), out.faultInjection.config.Abort.Percentage.Numerator)

				// No delay should be set
				assert.Nil(t, out.faultInjection.config.Delay)
			},
		},
		{
			name: "abort with custom percentage",
			input: &kgateway.FaultInjection{
				Abort: &kgateway.FaultInjectionAbort{
					HTTPStatus: 500,
					Percentage: ptr.To(int32(25)),
				},
			},
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				require.NotNil(t, out.faultInjection)
				require.NotNil(t, out.faultInjection.config.Abort)
				assert.Equal(t, uint32(500), out.faultInjection.config.Abort.GetHttpStatus())
				assert.Equal(t, uint32(25), out.faultInjection.config.Abort.Percentage.Numerator)
			},
		},
		{
			name: "both delay and abort",
			input: &kgateway.FaultInjection{
				Delay: &kgateway.FaultInjectionDelay{
					FixedDelay: metav1.Duration{Duration: 1 * time.Second},
					Percentage: ptr.To(int32(30)),
				},
				Abort: &kgateway.FaultInjectionAbort{
					HTTPStatus: 429,
					Percentage: ptr.To(int32(10)),
				},
			},
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				require.NotNil(t, out.faultInjection)
				require.NotNil(t, out.faultInjection.config)
				assert.False(t, out.faultInjection.disabled)

				// Check delay
				require.NotNil(t, out.faultInjection.config.Delay)
				assert.Equal(t, int64(1), out.faultInjection.config.Delay.GetFixedDelay().Seconds)
				assert.Equal(t, uint32(30), out.faultInjection.config.Delay.Percentage.Numerator)

				// Check abort
				require.NotNil(t, out.faultInjection.config.Abort)
				assert.Equal(t, uint32(429), out.faultInjection.config.Abort.GetHttpStatus())
				assert.Equal(t, uint32(10), out.faultInjection.config.Abort.Percentage.Numerator)
			},
		},
		{
			name: "disable fault injection",
			input: &kgateway.FaultInjection{
				Disable: &shared.PolicyDisable{},
			},
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				require.NotNil(t, out.faultInjection)
				assert.True(t, out.faultInjection.disabled)
				assert.Nil(t, out.faultInjection.config)
			},
		},
		{
			name: "millisecond delay",
			input: &kgateway.FaultInjection{
				Delay: &kgateway.FaultInjectionDelay{
					FixedDelay: metav1.Duration{Duration: 500 * time.Millisecond},
				},
			},
			validate: func(t *testing.T, out *trafficPolicySpecIr) {
				require.NotNil(t, out.faultInjection)
				require.NotNil(t, out.faultInjection.config.Delay)
				fixedDelay := out.faultInjection.config.Delay.GetFixedDelay()
				assert.Equal(t, int32(500000000), fixedDelay.Nanos) // 500ms = 500,000,000 nanoseconds
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := &kgateway.TrafficPolicy{
				Spec: kgateway.TrafficPolicySpec{
					FaultInjection: tt.input,
				},
			}
			out := &trafficPolicySpecIr{}
			constructFaultInjection(in, out)
			tt.validate(t, out)
		})
	}
}

func TestFaultInjectionIR_Equals(t *testing.T) {
	tests := []struct {
		name     string
		ir1      *faultInjectionIR
		ir2      PolicySubIR
		expected bool
	}{
		{
			name:     "both with nil config",
			ir1:      &faultInjectionIR{config: nil},
			ir2:      &faultInjectionIR{config: nil},
			expected: true,
		},
		{
			name: "first with nil config second with config",
			ir1:  &faultInjectionIR{config: nil},
			ir2: &faultInjectionIR{
				config: &faultv3.HTTPFault{},
			},
			expected: false,
		},
		{
			name: "first with config second with nil config",
			ir1: &faultInjectionIR{
				config: &faultv3.HTTPFault{},
			},
			ir2:      &faultInjectionIR{config: nil},
			expected: false,
		},
		{
			name: "different types",
			ir1: &faultInjectionIR{
				config: &faultv3.HTTPFault{},
			},
			ir2:      &corsIR{}, // different type
			expected: false,
		},
		{
			name:     "both disabled",
			ir1:      &faultInjectionIR{disabled: true},
			ir2:      &faultInjectionIR{disabled: true},
			expected: true,
		},
		{
			name:     "one disabled one not",
			ir1:      &faultInjectionIR{disabled: true},
			ir2:      &faultInjectionIR{disabled: false},
			expected: false,
		},
		{
			name: "same config",
			ir1: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Delay: &commonv3.FaultDelay{
						FaultDelaySecifier: &commonv3.FaultDelay_FixedDelay{
							FixedDelay: durationpb.New(5 * time.Second),
						},
						Percentage: &typev3.FractionalPercent{
							Numerator:   50,
							Denominator: typev3.FractionalPercent_HUNDRED,
						},
					},
				},
			},
			ir2: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Delay: &commonv3.FaultDelay{
						FaultDelaySecifier: &commonv3.FaultDelay_FixedDelay{
							FixedDelay: durationpb.New(5 * time.Second),
						},
						Percentage: &typev3.FractionalPercent{
							Numerator:   50,
							Denominator: typev3.FractionalPercent_HUNDRED,
						},
					},
				},
			},
			expected: true,
		},
		{
			name: "different delay duration",
			ir1: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Delay: &commonv3.FaultDelay{
						FaultDelaySecifier: &commonv3.FaultDelay_FixedDelay{
							FixedDelay: durationpb.New(5 * time.Second),
						},
					},
				},
			},
			ir2: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Delay: &commonv3.FaultDelay{
						FaultDelaySecifier: &commonv3.FaultDelay_FixedDelay{
							FixedDelay: durationpb.New(10 * time.Second),
						},
					},
				},
			},
			expected: false,
		},
		{
			name: "different abort status",
			ir1: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Abort: &faultv3.FaultAbort{
						ErrorType: &faultv3.FaultAbort_HttpStatus{
							HttpStatus: 500,
						},
					},
				},
			},
			ir2: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Abort: &faultv3.FaultAbort{
						ErrorType: &faultv3.FaultAbort_HttpStatus{
							HttpStatus: 503,
						},
					},
				},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.ir1.Equals(tt.ir2)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestFaultInjectionIR_Validate(t *testing.T) {
	tests := []struct {
		name    string
		ir      *faultInjectionIR
		wantErr bool
	}{
		{
			name:    "nil IR",
			ir:      nil,
			wantErr: false,
		},
		{
			name:    "nil config",
			ir:      &faultInjectionIR{config: nil},
			wantErr: false,
		},
		{
			name: "valid delay config",
			ir: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Delay: &commonv3.FaultDelay{
						FaultDelaySecifier: &commonv3.FaultDelay_FixedDelay{
							FixedDelay: durationpb.New(5 * time.Second),
						},
						Percentage: &typev3.FractionalPercent{
							Numerator:   50,
							Denominator: typev3.FractionalPercent_HUNDRED,
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "valid abort config",
			ir: &faultInjectionIR{
				config: &faultv3.HTTPFault{
					Abort: &faultv3.FaultAbort{
						ErrorType: &faultv3.FaultAbort_HttpStatus{
							HttpStatus: 503,
						},
						Percentage: &typev3.FractionalPercent{
							Numerator:   25,
							Denominator: typev3.FractionalPercent_HUNDRED,
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name:    "disabled config",
			ir:      &faultInjectionIR{disabled: true},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.ir.Validate()
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
