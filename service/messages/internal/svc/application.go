package svc

import (
	"github.com/wujunhui99/agents_im/service/messages/internal/application/command"
	"github.com/wujunhui99/agents_im/service/messages/internal/application/port"
	"github.com/wujunhui99/agents_im/service/messages/internal/application/query"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/clock"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/event"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/idgen"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/persistence/postgres"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/queue"
	infrarpc "github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/rpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/publicmap"
)

// Application is the composition root's assembled set of use cases: the only
// object the gRPC adapters (logic/) talk to. Everything below it (domain,
// repositories, queue, ACL adapters) is constructed here and nowhere else.
type Application struct {
	SendMessage      *command.SendMessageHandler
	MarkRead         *command.MarkReadHandler
	ListMessages     *query.ListMessagesHandler
	ConversationSeqs *query.ConversationSeqsHandler
}

// App lazily assembles the application layer from the service context's
// infrastructure dependencies.
//
// It is lazy (and memoized) rather than built in NewServiceContext so that
// hand-built service contexts — the unit tests and the integration tests — get
// the same wiring without duplicating the composition root. The adapters are
// thin: they wrap the already-constructed models, batcher, pipeline and ACL
// clients, so building them is cheap and side-effect free.
func (c *ServiceContext) App() *Application {
	if c == nil {
		return nil
	}
	c.appMu.Lock()
	defer c.appMu.Unlock()
	if c.app != nil {
		return c.app
	}

	// The composition root selects the storage backend (Storage.Backend). A
	// hand-built ServiceContext (unit/integration tests) leaves Storage nil and
	// keeps the historical Postgres wiring.
	store := c.Storage
	if store == nil {
		store = postgres.NewStore(c.Messages, c.Threads, c.States, c.WriteBatcher)
	}
	access := infrarpc.NewAccess(c.Groups)
	events := event.NewNoopPublisher()
	systemClock := clock.New()
	ids := idgen.New(c.MsgIDGen)
	admission := queue.NewAdmission(c.Pipeline)
	projector := queue.NewStateProjector(c.Pipeline, c.StateApplier)
	delivery := queue.NewDeliveryPublisher(c.Pipeline)

	// A nil *asyncwrite.Producer must stay a nil port.AsyncWriter: a typed nil in
	// the interface would switch the write path to async and panic on first use.
	var asyncWriter port.AsyncWriter
	if c.AsyncProducer != nil {
		asyncWriter = c.AsyncProducer
	}

	c.app = &Application{
		SendMessage: command.NewSendMessageHandler(command.SendMessageDeps{
			Clock:     systemClock,
			IDs:       ids,
			Messages:  store.Messages(),
			Admission: admission,
			Projector: projector,
			Delivery:  delivery,
			Events:    events,
			Async:     asyncWriter,
			PublicIDs: publicIDs(c.PublicMap),
		}),
		MarkRead: command.NewMarkReadHandler(command.MarkReadDeps{
			States:     store.States(),
			UnitOfWork: store,
			Access:     access,
			Clock:      systemClock,
			Events:     events,
		}),
		ListMessages: query.NewListMessagesHandler(query.ListMessagesDeps{
			Messages: store.Messages(),
			States:   store.States(),
			Access:   access,
		}),
		ConversationSeqs: query.NewConversationSeqsHandler(query.ConversationSeqsDeps{
			States: store.States(),
			Access: access,
		}),
	}
	return c.app
}

// publicIDs keeps a typed-nil *publicmap.Enricher out of the port interface; a
// hand-built test context without a directory keeps the old behavior.
func publicIDs(enricher *publicmap.Enricher) port.PublicIDEnricher {
	if enricher == nil {
		return nil
	}
	return enricher
}
