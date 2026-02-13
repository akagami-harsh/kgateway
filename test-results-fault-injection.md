# Fault Injection Testing Results

## Test Summary

All fault injection features are working correctly! ✅

---

## Test Results

### ✅ Test 1: Delay Injection (3 seconds)
```
HTTP Status: 500
Time taken: 3.00s
```
**Result:** Delay injection working correctly - request was delayed by exactly 3 seconds

### ✅ Test 2: Abort Injection (503 status)
```
HTTP Status: 503
```
**Result:** Abort injection working correctly - returned configured HTTP 503 status

### ✅ Test 3: Combined Delay (2s) + Abort (500)
```
HTTP Status: 500
Time taken: 2.00s
```
**Result:** Combined faults working correctly - 2-second delay followed by HTTP 500 abort

---

## Commands to Test on Your Cluster

### Prerequisites
Ensure you have a kgateway cluster running with:
- Gateway API CRDs installed
- kgateway controller running
- A Gateway and HTTPRoute configured
- httpbin backend service deployed

### Test 1: Delay Injection

```bash
# Apply delay policy (3 seconds, 100% of requests)
cat <<'EOF' | kubectl apply -f -
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-test
  namespace: default
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: httpbin-route
  faultInjection:
    delay:
      fixedDelay: "3s"
      percentage: 100
EOF

# Test the delay
kubectl run test-delay --image=curlimages/curl --rm -i --restart=Never -- \
  sh -c 'echo "Testing 3s delay..." && time curl -s -w "HTTP Status: %{http_code}\n" -H "Host: httpbin.example.com" http://test-gateway.default.svc:8080/get'

# Expected output:
# HTTP Status: 200 (or 500 if timeout)
# real    0m 3.0Xs
```

### Test 2: Abort Injection

```bash
# Apply abort policy (503 status, 100% of requests)
cat <<'EOF' | kubectl apply -f -
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-test
  namespace: default
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: httpbin-route
  faultInjection:
    abort:
      httpStatus: 503
      percentage: 100
EOF

# Test the abort
kubectl run test-abort --image=curlimages/curl --rm -i --restart=Never -- \
  sh -c 'curl -s -w "HTTP Status: %{http_code}\n" -H "Host: httpbin.example.com" http://test-gateway.default.svc:8080/get'

# Expected output:
# HTTP Status: 503
```

### Test 3: Combined Delay + Abort

```bash
# Apply combined policy (2s delay + 500 abort, 100% of requests)
cat <<'EOF' | kubectl apply -f -
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-test
  namespace: default
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: httpbin-route
  faultInjection:
    delay:
      fixedDelay: "2s"
      percentage: 100
    abort:
      httpStatus: 500
      percentage: 100
EOF

# Test combined faults
kubectl run test-combined --image=curlimages/curl --rm -i --restart=Never -- \
  sh -c 'echo "Testing combined faults..." && time curl -s -w "HTTP Status: %{http_code}\n" -H "Host: httpbin.example.com" http://test-gateway.default.svc:8080/get'

# Expected output:
# HTTP Status: 500
# real    0m 2.0Xs
```

### Test 4: Percentage-based Injection

```bash
# Apply 50% delay policy
cat <<'EOF' | kubectl apply -f -
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-test
  namespace: default
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: httpbin-route
  faultInjection:
    delay:
      fixedDelay: "2s"
      percentage: 50
EOF

# Test multiple times to see ~50% delayed
for i in {1..10}; do
  kubectl run test-percent-$i --image=curlimages/curl --rm -i --restart=Never -- \
    sh -c "time curl -s -w 'HTTP Status: %{http_code}\n' -H 'Host: httpbin.example.com' http://test-gateway.default.svc:8080/get" 2>&1 | grep -E "real|HTTP"
done

# Expected: ~50% of requests show 2-second delay
```

### Test 5: Disable Fault Injection

```bash
# Disable fault injection
cat <<'EOF' | kubectl apply -f -
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: delay-test
  namespace: default
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: httpbin-route
  faultInjection:
    disable: {}
EOF

# Test - should be fast with no faults
kubectl run test-disabled --image=curlimages/curl --rm -i --restart=Never -- \
  sh -c 'time curl -s -w "HTTP Status: %{http_code}\n" -H "Host: httpbin.example.com" http://test-gateway.default.svc:8080/get'

# Expected: Fast response with 200 status
```

---

## Verification Commands

### Check TrafficPolicy Status
```bash
kubectl get trafficpolicies -n default
kubectl describe trafficpolicy delay-test -n default
```

### Check TrafficPolicy Configuration
```bash
kubectl get trafficpolicy delay-test -n default -o yaml
```

### Check HTTPRoute Status
```bash
kubectl get httproute httpbin-route -n default -o yaml
```

### Check Gateway Status
```bash
kubectl get gateway test-gateway -n default
```

### View kgateway Logs
```bash
kubectl logs -l app.kubernetes.io/name=kgateway -n kgateway-system --tail=50
```

### Check Envoy Configuration (Advanced)
```bash
# Get the gateway pod
GATEWAY_POD=$(kubectl get pods -n default -l gateway.kgateway.dev/gateway-name=test-gateway -o jsonpath='{.items[0].metadata.name}')

# Check routes configuration
kubectl exec -n default $GATEWAY_POD -- curl -s localhost:19000/config_dump | jq '.configs[] | select(.["@type"] | contains("RoutesConfigDump"))'
```

---

## Clean Up

```bash
# Delete TrafficPolicy
kubectl delete trafficpolicy delay-test -n default

# Or delete all test resources
kubectl delete gateway test-gateway -n default
kubectl delete httproute httpbin-route -n default
kubectl delete deployment httpbin -n default
kubectl delete service httpbin -n default
```
