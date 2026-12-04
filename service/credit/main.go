// service/credit is an independent prepaid-credit microservice (issue #704).
//
// It is a REST service (default :8092) backed only by PostgreSQL, using the
// credit schema. There is no ticker/cron: every account read or write first
// expires due grants inside its transaction (lazy expiry). Admin endpoints use
// the X-Admin-Token shared secret; business endpoints accept the shared Agent /
// human JWT or an X-Internal-Token service token.
package main

import (
	"context"
	"flag"
	"log"
	"time"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/credit/internal/config"
	"github.com/wujunhui99/agents_im/service/credit/internal/handler"
	"github.com/wujunhui99/agents_im/service/credit/internal/svc"
)

func main() {
	configFile := flag.String("f", "etc/credit.yaml", "the config file")
	flag.Parse()
	run(*configFile)
}

// run loads the credit config and serves it until SIGTERM.
func run(configFile string) {
	observability.InstallRedactingLogger()
	observability.StartPProfFromEnv("PPROF_ADDR")

	var c config.Config
	conf.MustLoad(configFile, &c, conf.UseEnv())
	c, err := c.Resolve()
	if err != nil {
		log.Fatalf("resolve credit config: %v", err)
	}

	shutdownTracing, err := observability.InitServiceTracing(context.Background(), c.Tracing, c.Name)
	if err != nil {
		log.Fatalf("init tracing: %v", err)
	}
	defer func() {
		if err := observability.ShutdownTracing(shutdownTracing); err != nil {
			log.Printf("shutdown tracing: %v", err)
		}
	}()

	startupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	serviceContext, err := svc.NewServiceContext(startupCtx, c)
	cancel()
	if err != nil {
		log.Fatalf("build credit service context: %v", err)
	}
	defer serviceContext.Close()

	if c.Admin.Token == "" {
		log.Printf("credit: Admin.Token is empty; /admin/credit/* will fail closed")
	}
	if c.Internal.Token == "" {
		log.Printf("credit: Internal.Token is empty; X-Internal-Token callers are disabled")
	}

	server := rest.MustNewServer(c.RestConf)
	defer server.Stop()
	handler.Register(server, serviceContext.Handler)

	log.Printf("starting credit service at %s:%d", c.Host, c.Port)
	server.Start()
}
