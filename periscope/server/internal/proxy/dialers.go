// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

// ClusterDialer is the in-cluster dialer: the companion Service DNS name.
// Use when the server runs inside the cluster (production path).
type ClusterDialer struct{}

func (ClusterDialer) Dial(_ context.Context, namespace, service string, port int32) (string, error) {
	return fmt.Sprintf("%s.%s.svc.cluster.local:%d", service, namespace, port), nil
}

// Reset is a no-op: the cluster dialer holds no cached connections.
func (ClusterDialer) Reset(_, _ string) {}

// FallbackDialer tries the in-cluster Service DNS path first and falls
// back to the tunneled dialer. It exists for kubeconfigs that point at
// the SAME cluster the server runs in, but through a DIFFERENT API
// server address (external/LB IP vs the in-cluster ClusterIP):
// sameCluster's host comparison fails there, yet the server pod can
// still reach the user's services via plain cluster DNS — which is far
// more robust than an SPDY port-forward tunnel (which needs create on
// pods/portforward and dies with backing pods).
//
// Dial verifies reachability with a real TCP connect: cluster DNS
// resolves the service even when no endpoints back it, so "resolved"
// alone would lie. On any resolution/connect failure the secondary
// (tunnel) dialer takes over — genuinely foreign clusters pay one fast
// NXDOMAIN and tunnel as before.
type FallbackDialer struct {
	Primary   Dialer // ClusterDialer: Service DNS
	Secondary Dialer // PortForwardDialer: SPDY tunnel
	// Timeout bounds the connectivity probe (DNS + TCP connect).
	Timeout time.Duration
}

func (d FallbackDialer) timeout() time.Duration {
	if d.Timeout > 0 {
		return d.Timeout
	}
	return 2 * time.Second
}

func (d FallbackDialer) Dial(ctx context.Context, namespace, service string, port int32) (string, error) {
	host := fmt.Sprintf("%s.%s.svc.cluster.local", service, namespace)
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))
	conn, err := net.DialTimeout("tcp", target, d.timeout())
	if err == nil {
		conn.Close() // reachable in-cluster — Service DNS is the right path
		return target, nil
	}
	return d.Secondary.Dial(ctx, namespace, service, port)
}

// Reset clears caches on BOTH paths: the tunnel's backing pod may have
// moved even when the primary path was the one that answered last.
func (d FallbackDialer) Reset(namespace, service string) {
	d.Primary.Reset(namespace, service)
	d.Secondary.Reset(namespace, service)
}

// PortForwardDialer is the dev scaffolding dialer (shortcut ledger): the
// server runs on the developer host, where ClusterIPs are unreachable, so
// it tunnels to a backing pod via the API server's SPDY port-forward and
// dials localhost. Tunnels are cached per pod; failures clear the cache
// and the next dial retries (pods move).
type PortForwardDialer struct {
	kcs *kubernetes.Clientset
	cfg *rest.Config

	mu      sync.Mutex
	tunnels map[string]*tunnel
}

func NewPortForwardDialer(cfg *rest.Config) (*PortForwardDialer, error) {
	kcs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &PortForwardDialer{kcs: kcs, cfg: cfg, tunnels: map[string]*tunnel{}}, nil
}

type tunnel struct {
	localPort int
	ready     chan struct{}
	err       error
}

func (d *PortForwardDialer) Dial(ctx context.Context, namespace, service string, port int32) (string, error) {
	podName, podPort, err := d.backingPod(ctx, namespace, service, port)
	if err != nil {
		return "", err
	}
	t, err := d.ensureTunnel(namespace, podName, podPort)
	if err != nil {
		return "", err
	}
	select {
	case <-t.ready:
		if t.err != nil {
			return "", t.err
		}
		return fmt.Sprintf("localhost:%d", t.localPort), nil
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(15 * time.Second):
		return "", fmt.Errorf("port-forward to %s/%s timed out", namespace, podName)
	}
}

// resolveNamedPort maps a named targetPort to the container port number
// declared on the pod's containers; falls back to fallbackPort.
func resolveNamedPort(p *corev1.Pod, name string, fallbackPort int32) int32 {
	for _, c := range p.Spec.Containers {
		for _, cp := range c.Ports {
			if cp.Name == name && cp.ContainerPort > 0 {
				return cp.ContainerPort
			}
		}
	}
	return fallbackPort
}

// Reset drops cached tunnels for (namespace, service) — called before a
// transparent retry when a freshly restarted pod EOFs mid-request.
func (d *PortForwardDialer) Reset(namespace, service string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	prefix := namespace + "/"
	for key := range d.tunnels {
		if strings.HasPrefix(key, prefix) {
			delete(d.tunnels, key)
		}
	}
}

// backingPod finds a running pod behind the service and its container port.
func (d *PortForwardDialer) backingPod(ctx context.Context, namespace, service string, port int32) (string, int32, error) {
	svc, err := d.kcs.CoreV1().Services(namespace).Get(ctx, service, metav1.GetOptions{})
	if err != nil {
		return "", 0, fmt.Errorf("companion service %s/%s: %w", namespace, service, err)
	}
	sel := labels.Set(svc.Spec.Selector).AsSelector()

	pods, err := d.kcs.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", 0, err
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.Phase != corev1.PodRunning || !sel.Matches(labels.Set(p.Labels)) {
			continue
		}
		podPort := port
		for _, sp := range svc.Spec.Ports {
			if sp.Port != port {
				continue
			}
			if sp.TargetPort.IntValue() > 0 {
				podPort = int32(sp.TargetPort.IntValue())
			} else if sp.TargetPort.Type == intstr.String {
				// Named targetPort (e.g. "http"): resolve through the pod's
				// container ports — containerPort maps name -> number.
				podPort = resolveNamedPort(p, sp.TargetPort.StrVal, podPort)
			}
		}
		return p.Name, podPort, nil
	}
	return "", 0, fmt.Errorf("no running pod behind %s/%s", namespace, service)
}

func (d *PortForwardDialer) ensureTunnel(namespace, pod string, port int32) (*tunnel, error) {
	key := fmt.Sprintf("%s/%s:%d", namespace, pod, port)
	d.mu.Lock()
	if t, ok := d.tunnels[key]; ok {
		d.mu.Unlock()
		return t, nil
	}
	t := &tunnel{ready: make(chan struct{})}
	d.tunnels[key] = t
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			delete(d.tunnels, key)
			d.mu.Unlock()
			close(t.ready)
		}()
		t.localPort, t.err = d.startForward(namespace, pod, port)
	}()
	return t, nil
}

func (d *PortForwardDialer) startForward(namespace, pod string, port int32) (int, error) {
	roundTripper, upgrader, err := spdy.RoundTripperFor(d.cfg)
	if err != nil {
		return 0, err
	}
	serverURL := d.cfg.Host + fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/portforward", namespace, pod)
	u, err := url.Parse(serverURL)
	if err != nil {
		return 0, err
	}
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: roundTripper}, http.MethodPost, u)

	stop := make(chan struct{})
	ready := make(chan struct{})
	pf, err := portforward.New(dialer, []string{fmt.Sprintf("0:%d", port)}, stop, ready, io.Discard, os.Stderr)
	if err != nil {
		return 0, err
	}
	errCh := make(chan error, 1)
	go func() { errCh <- pf.ForwardPorts() }()

	select {
	case <-ready:
	case err := <-errCh:
		return 0, fmt.Errorf("port-forward: %w", err)
	case <-time.After(10 * time.Second):
		close(stop)
		return 0, fmt.Errorf("port-forward readiness timeout")
	}
	ports, err := pf.GetPorts()
	if err != nil || len(ports) == 0 {
		return 0, fmt.Errorf("port-forward ports: %v", err)
	}
	go func() {
		<-errCh
		close(stop)
	}()
	return int(ports[0].Local), nil
}
