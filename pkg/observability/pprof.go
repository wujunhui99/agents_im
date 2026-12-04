package observability

import (
	"net/http"
	"net/http/pprof"
	"os"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"
)

// StartPProfFromEnv starts a loopback-only pprof endpoint when envName is set
// (for example PPROF_ADDR=127.0.0.1:6061). It is opt-in so production pods do
// not expose profiling by default; bind to 127.0.0.1 and reach it via
// kubectl port-forward or exec.
func StartPProfFromEnv(envName string) {
	addr := strings.TrimSpace(os.Getenv(envName))
	if addr == "" {
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	go func() {
		logx.Infof("pprof listening on %s", addr)
		if err := http.ListenAndServe(addr, mux); err != nil {
			logx.Errorf("pprof server stopped: %v", err)
		}
	}()
}
