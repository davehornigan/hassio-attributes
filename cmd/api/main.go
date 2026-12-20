package main

import (
	"context"
	"fmt"
	"github.com/davehornigan/hassio-attributes/pkg/config"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/gofiber/fiber/v2/middleware/healthcheck"
	"os"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/fiber/v2/middleware/requestid"
	"github.com/sirupsen/logrus"

	"entgo.io/ent/dialect"
	_ "github.com/lib/pq"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/graph"
	"github.com/davehornigan/hassio-attributes/internal/attrs"
	"github.com/davehornigan/hassio-attributes/internal/ha"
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

	// Connect to PostgreSQL
	client, err := ent.Open(dialect.Postgres, dbCfg.GetDsnString())
	if err != nil {
		log.WithError(err).Fatal("failed to connect to database")
	}
	defer client.Close()

	// Every clock is stored in UTC, whichever zone it arrived in. Registered
	// before anything else so no write path can bypass it.
	client.Attribute.Use(attrs.NormalizeHook())

	if err := client.Schema.Create(context.Background()); err != nil {
		log.WithError(err).Fatal("failed creating schema")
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

		raw, err := mqttpub.RawDB(dsn)
		if err != nil {
			log.WithError(err).Fatal("failed to open notify connection")
		}
		defer raw.Close()

		publisher = mqttpub.New(client, raw, dsn, mqttCfg, mqttLog)
		// Registered on every replica: the hook only announces the change,
		// the leader is the one that publishes it.
		client.Attribute.Use(publisher.Hook())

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
			if publisher != nil {
				if err := publisher.Reconcile(c); err != nil {
					log.WithError(err).Debug("reconcile after user sync failed")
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

	// Inject request ID into context
	srv.AroundOperations(func(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
		if rid := ctx.Value(fiber.HeaderXRequestID); rid != nil {
			ctx = context.WithValue(ctx, "request_id", rid)
			ctx = context.WithValue(ctx, "logger", log.WithField("request_id", rid))
		}
		return next(ctx)
	})

	// Mount GraphQL endpoints via adaptor
	app.All("/query", adaptor.HTTPHandler(srv))
	// Playground lives on its own path: the root is reserved for the frontend.
	app.Get("/playground", adaptor.HTTPHandler(playground.Handler("GraphQL", "/query")))

	// The page itself, baked into the binary. Registered last so it only
	// catches what the endpoints above did not.
	app.Use("/", adaptor.HTTPHandler(web.Handler()))

	log.WithFields(logrus.Fields{"port": srvCfg.Port, "version": version}).
		Info("🚀 API ready (ui: /, playground: /playground)")
	if err := app.Listen(fmt.Sprintf(":%d", srvCfg.Port)); err != nil {
		log.WithError(err).Fatal("server exited with error")
	}
}
