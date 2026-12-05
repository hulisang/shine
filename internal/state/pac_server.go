package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RenderPACScript produces the JavaScript PAC script served by the local PAC HTTP server.
// If customScript is non-empty, placeholders (%proxy_host%, %proxy_port%, %mixed-port%) are expanded;
// otherwise a standard FindProxyForURL script is generated from host, port, and bypass rules.
func RenderPACScript(customScript, host string, port int, bypass []string) string {
	host = normalizePACProxyHost(host)
	portStr := strconv.Itoa(port)
	if trimmed := strings.TrimSpace(customScript); trimmed != "" {
		replacer := strings.NewReplacer(
			"%proxy_host%", host,
			"%proxy_port%", portStr,
			"%mixed-port%", portStr,
		)
		return replacer.Replace(trimmed) + "\n"
	}
	return DefaultPACScript(host, port, bypass)
}

func normalizePACProxyHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" || strings.EqualFold(host, "localhost") {
		return "127.0.0.1"
	}
	return host
}

// DefaultPACScript builds a standard PAC script returning DIRECT for bypass rules and PROXY otherwise.
func DefaultPACScript(host string, port int, bypass []string) string {
	host = normalizePACProxyHost(host)
	var b strings.Builder
	b.WriteString("function FindProxyForURL(url, host) {\n")
	var conds []string
	hasPlain := false
	for _, raw := range bypass {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if strings.EqualFold(entry, "<local>") {
			if !hasPlain {
				conds = append(conds, "isPlainHostName(host)")
				hasPlain = true
			}
			continue
		}
		if ip, ipNet, err := net.ParseCIDR(entry); err == nil && ip.To4() != nil {
			mask := net.IP(ipNet.Mask).String()
			conds = append(conds, fmt.Sprintf("isInNet(host, %s, %s)", jsString(ipNet.IP.String()), jsString(mask)))
			continue
		}
		conds = append(conds, fmt.Sprintf("shExpMatch(host, %s)", jsString(entry)))
	}
	if !hasPlain {
		conds = append([]string{"isPlainHostName(host)"}, conds...)
	}
	if len(conds) > 0 {
		b.WriteString("  if (\n")
		for i, cond := range conds {
			b.WriteString("    ")
			b.WriteString(cond)
			if i < len(conds)-1 {
				b.WriteString(" ||")
			}
			b.WriteByte('\n')
		}
		b.WriteString("  ) {\n")
		b.WriteString("    return \"DIRECT\";\n")
		b.WriteString("  }\n")
	}
	fmt.Fprintf(&b, "  return %s;\n", jsString(fmt.Sprintf("PROXY %s:%d; DIRECT", host, port)))
	b.WriteString("}\n")
	return b.String()
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

type localPACServer struct {
	mu          sync.RWMutex
	script      string
	rev         uint64
	port        int
	desiredPort int
	ln          net.Listener
	srv         *http.Server
	stopped     bool
	done        chan struct{}
}

func startLocalPACServer(desiredPort int, script string, onUnexpectedStop func(err error)) (*localPACServer, error) {
	if desiredPort < 0 || desiredPort > 65535 {
		return nil, fmt.Errorf("无效 PAC 端口：%d", desiredPort)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(desiredPort))
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return nil, fmt.Errorf("启动本地 PAC 服务失败（%s）：%w", addr, err)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	p := &localPACServer{
		script:      script,
		rev:         1,
		port:        actualPort,
		desiredPort: desiredPort,
		ln:          ln,
		done:        make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/proxy.pac", p.handlePAC)
	mux.HandleFunc("/", p.handlePAC)
	p.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 3 * time.Second,
	}

	go func() {
		defer close(p.done)
		serveErr := p.srv.Serve(ln)
		p.mu.RLock()
		intentional := p.stopped
		p.mu.RUnlock()
		if !intentional && !errors.Is(serveErr, http.ErrServerClosed) && onUnexpectedStop != nil {
			onUnexpectedStop(serveErr)
		}
	}()
	return p, nil
}

func (p *localPACServer) handlePAC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	p.mu.RLock()
	body := p.script
	p.mu.RUnlock()
	w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(body))
	}
}

func (p *localPACServer) updateScript(script string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if script != p.script {
		p.script = script
		p.rev++
	}
	return fmt.Sprintf("http://127.0.0.1:%d/proxy.pac?v=%d", p.port, p.rev)
}

func (p *localPACServer) url() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return fmt.Sprintf("http://127.0.0.1:%d/proxy.pac?v=%d", p.port, p.rev)
}

func (p *localPACServer) stop() {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		<-p.done
		return
	}
	p.stopped = true
	srv := p.srv
	p.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = srv.Shutdown(ctx)
	cancel()
	<-p.done
}
