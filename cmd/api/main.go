package main

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/davehornigan/hassio-attributes/pkg/config"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/gofiber/fiber/v2/middleware/healthcheck"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/fiber/v2/middleware/requestid"
	"github.com/sirupsen/logrus"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "github.com/lib/pq"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/graph"
	"github.com/davehornigan/hassio-attributes/internal/attrs"
	"github.com/davehornigan/hassio-attributes/internal/ha"
	"github.com/davehornigan/hassio-attributes/internal/icons"
	"github.com/davehornigan/hassio-attributes/internal/legacy"
	mqttpub "github.com/davehornigan/hassio-attributes/internal/mqtt"
	"github.com/davehornigan/hassio-attributes/internal/web"
)

// version is the release tag, injected at build time with
// -ldflags "-X main.version=..."; "dev" in a local build.
var version = "dev"

var (
	dbCfg   config.DatabaseConfig
	mqttCfg config.MqttConfig
	srvCfg  config.ServerConfig
	haCfg   config.HaConfig
)

func init() {
	config.LoadConfig(&dbCfg)
	config.LoadConfig(&mqttCfg)
	config.LoadConfig(&srvCfg)
	config.LoadConfig(&haCfg)
}

func main() {
	// Setup logrus
	log := logrus.New()
	log.SetFormatter(&logrus.JSONFormatter{})
	log.SetOutput(os.Stdout)
	log.SetLevel(logrus.DebugLevel)

	// Connect to PostgreSQL.
	//
	// The pool is bounded on purpose. Postgres here is shared with every
	// other service in the house and hands out a few dozen connection slots
	// in all; an unbounded pool times three replicas means one page load,
	// which resolves a field per row, can take the lot and leave the rest of
	// the house unable to connect. Queries wait for a connection instead,
	// which is the slower failure and the recoverable one.
	db, err := sql.Open("postgres", dbCfg.GetDsnString())
	if err != nil {
		log.WithError(err).Fatal("failed to connect to database")
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer client.Close()

	// Every clock is stored in UTC, whichever zone it arrived in. Registered
	// before anything else so no write path can bypass it.
	client.AttributeValue.Use(attrs.NormalizeHook())
	client.Attribute.Use(attrs.DefaultHook())

	// The rows written before attributes were split from the people holding
	// them. The old table has to step aside before ent builds the new one in
	// its place, and is read back into the new shape once it has.
	raw, err := mqttpub.RawDB(dbCfg.GetDsnString())
	if err != nil {
		log.WithError(err).Fatal("failed to open the migration connection")
	}
	defer raw.Close()

	legacyLog := log.WithField("component", "legacy")
	if err := legacy.PrepareSchema(context.Background(), raw, legacyLog); err != nil {
		log.WithError(err).Fatal("failed preparing the old attributes table")
	}

	if err := client.Schema.Create(context.Background()); err != nil {
		log.WithError(err).Fatal("failed creating schema")
	}

	if err := legacy.Split(context.Background(), raw, client, legacyLog); err != nil {
		log.WithError(err).Fatal("failed splitting the old attributes table")
	}

	// Having an attribute is a row now, not something a default implies.
	// Whoever was being published one without a row of their own keeps it.
	if err := legacy.BindPeopleFollowingDefaults(context.Background(), raw, client, legacyLog); err != nil {
		log.WithError(err).Fatal("failed giving people the attributes they were following")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Mirror attributes into Home Assistant over MQTT discovery. Disabled by
	// default: while the REST poll in packages/people is still the source of
	// truth, only one instance should be publishing.
	var publisher *mqttpub.Publisher
	if mqttCfg.Enabled {
		mqttLog := log.WithField("component", "mqtt")
		dsn := dbCfg.GetDsnString()

		notifyDB, err := mqttpub.RawDB(dsn)
		if err != nil {
			log.WithError(err).Fatal("failed to open notify connection")
		}
		defer notifyDB.Close()

		publisher = mqttpub.New(client, notifyDB, dsn, mqttCfg, mqttLog)
		// Registered on every replica: the hooks only announce the change,
		// the leader is the one that publishes it. Two of them, because a
		// change to a description reaches every person holding it while a
		// change to a value reaches one.
		client.AttributeValue.Use(publisher.ValueHook())
		client.Attribute.Use(publisher.AttributeHook())
		client.User.Use(publisher.UserHook())

		go func() {
			if err := mqttpub.RunAsLeader(ctx, dsn, mqttLog, publisher.Run); err != nil {
				log.WithError(err).Error("mqtt publisher stopped")
			}
		}()
	} else {
		log.Info("mqtt publishing is disabled (MQTT_ENABLED)")
	}

	// Keep the users table in step with the people in Home Assistant, so
	// devices carry names instead of user ids. Idempotent, so it is harmless
	// for every replica to run it.
	var syncer *ha.Syncer
	if haCfg.SyncEnabled {
		haLog := log.WithField("component", "ha")
		syncer = ha.NewSyncer(client,
			ha.Client{WSURL: haCfg.WSURL, Token: haCfg.Token, Log: haLog}, haLog)

		go syncer.Run(ctx, haCfg.SyncInterval, func(c context.Context) {
			// Names may have changed: let the published devices follow.
			// Announced rather than published, because every replica syncs
			// and only one of them is connected to the broker — the others
			// would spend the attempt failing, one logged error per entity.
			if publisher != nil {
				if err := publisher.AnnounceReconcile(c); err != nil {
					log.WithError(err).Debug("announcing the reconcile after user sync failed")
				}
			}
		})
	} else {
		log.Info("home assistant user sync is disabled (HA_SYNC_ENABLED)")
	}

	// Setup Fiber app
	app := fiber.New()
	app.Use(recover.New())
	app.Use(requestid.New())
	app.Use(logger.New(logger.Config{
		Format:     "[${time}] ${ip} ${status} - ${latency} ${method} ${path} - request_id=${locals:requestid}\n",
		TimeFormat: "2006-01-02T15:04:05Z07:00",
		Output:     os.Stdout,
	}))

	app.Use(healthcheck.New())

	app.Get("/version", func(c *fiber.Ctx) error {
		// now is UTC, like every instant this service hands out. It is here
		// so a clock that has drifted can be spotted from outside.
		return c.JSON(fiber.Map{
			"version": version,
			"now":     time.Now().UTC().Format(time.RFC3339),
		})
	})

	// GraphQL handler
	srv := handler.NewDefaultServer(graph.NewExecutableSchema(graph.Config{
		Resolvers: &graph.Resolver{Client: client, Syncer: syncer, Publisher: publisher},
	}))

	// Inject request ID into context.
	//
	// Read under the key the middleware really uses: the adaptor hands the
	// fasthttp context straight to the handler, and its Value reads the
	// Fiber locals. The header name was never a key there, so every GraphQL
	// log line used to come out without an id to match the request line.
	srv.AroundOperations(func(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
		if rid := ctx.Value(requestid.ConfigDefault.ContextKey); rid != nil {
			ctx = context.WithValue(ctx, "request_id", rid)
			ctx = context.WithValue(ctx, "logger", log.WithField("request_id", rid))
		}
		// Somewhere for this request to keep the attribute descriptions its
		// values point at: a list of everybody's values would otherwise read
		// the same handful of rows once per person.
		ctx = graph.WithAttributeCache(ctx)
		return next(ctx)
	})

	// GraphQL answers 200 whatever happens, so a failed mutation is invisible
	// in the HTTP log: the caller is told what went wrong and nobody here
	// keeps a copy. Everything the endpoint refuses is written down.
	srv.SetErrorPresenter(func(ctx context.Context, e error) *gqlerror.Error {
		presented := graphql.DefaultErrorPresenter(ctx, e)
		entry := requestLog(ctx, log).WithField("component", "graphql")
		if presented.Path != nil {
			entry = entry.WithField("path", presented.Path.String())
		}
		code, _ := presented.Extensions["code"].(string)
		if code != "" {
			entry = entry.WithField("code", code)
		}
		if graphql.HasOperationContext(ctx) {
			op := graphql.GetOperationContext(ctx)
			if op.OperationName != "" {
				entry = entry.WithField("operation", op.OperationName)
			}
			if op.RawQuery != "" {
				entry = entry.WithField("query", firstLine(op.RawQuery))
			}
		}
		// A malformed or unknown query is the caller's mistake, not this
		// service failing, and watching one must not page anybody.
		if code == "GRAPHQL_VALIDATION_FAILED" || code == "GRAPHQL_PARSE_FAILED" {
			entry.WithError(e).Warn("graphql: request refused")
		} else {
			entry.WithError(e).Error("graphql: request failed")
		}
		presented.Message = plainly(presented.Message)
		return presented
	})

	// A panic in a resolver is turned into a polite message for the caller;
	// the stack is no use to them and every use to whoever reads the logs.
	srv.SetRecoverFunc(func(ctx context.Context, err interface{}) error {
		requestLog(ctx, log).
			WithField("component", "graphql").
			WithField("panic", fmt.Sprint(err)).
			WithField("stack", string(debug.Stack())).
			Error("graphql: resolver panicked")
		return fmt.Errorf("internal server error")
	})

	// Mount GraphQL endpoints via adaptor
	app.All("/query", adaptor.HTTPHandler(srv))
	// Playground lives on its own path: the root is reserved for the frontend.
	app.Get("/playground", adaptor.HTTPHandler(playground.Handler("GraphQL", "/query")))

	// Material Design Icons, out of the binary rather than off a CDN: the
	// page has to work in a house with no way out to the internet.
	app.Use("/icons", adaptor.HTTPHandler(icons.Handler()))

	// The page itself, baked into the binary. Registered last so it only
	// catches what the endpoints above did not.
	app.Use("/", adaptor.HTTPHandler(web.Handler()))

	log.WithFields(logrus.Fields{"port": srvCfg.Port, "version": version}).
		Info("🚀 API ready (ui: /, playground: /playground)")
	if err := app.Listen(fmt.Sprintf(":%d", srvCfg.Port)); err != nil {
		log.WithError(err).Fatal("server exited with error")
	}
}

// requestLog picks up the entry carrying this request's id, so an error can be
// lined up with the HTTP log entry it belongs to. Falls back to the plain
// logger for the errors raised before an operation starts, which never see
// the middleware.
func requestLog(ctx context.Context, fallback *logrus.Logger) *logrus.Entry {
	if entry, ok := ctx.Value("logger").(*logrus.Entry); ok {
		return entry
	}
	return logrus.NewEntry(fallback)
}

// firstLine keeps the log readable: a query is many lines and the first one
// names the operation, which is all that is needed to find it again.
// plainly strips the machinery out of the messages a person reads in the
// form: the schema's own validators already say what is wrong, and a unique
// index failing means a name is taken, not that a constraint exists.
func plainly(msg string) string {
	// The length validator is ent's own, and says so in ent's words.
	if strings.Contains(msg, `field "Attribute.name"`) &&
		strings.Contains(msg, "greater than the required length") {
		return "an attribute name is at most 200 characters"
	}
	if _, rest, found := strings.Cut(msg, `ent: validator failed for field "Attribute.name": `); found {
		return rest
	}
	if strings.Contains(msg, "attributes_name_key") {
		return "there is already an attribute with that name"
	}
	return msg
}

func firstLine(query string) string {
	line := strings.TrimSpace(query)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if len(line) > 200 {
		line = line[:200] + "…"
	}
	return line
}
