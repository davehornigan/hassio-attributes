package mqtt

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
	"github.com/davehornigan/hassio-attributes/pkg/config"
	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
)

// Publisher mirrors attributes into Home Assistant over MQTT discovery.
//
// One instance is meant to be the only writer: it owns a last will on the
// availability topic, so a second instance dying would mark every entity
// unavailable while the first is still running.
type Publisher struct {
	db  *ent.Client
	raw *sql.DB
	dsn string
	cfg config.MqttConfig
	// loc is the house's zone, used to render a read-only time attribute as
	// the moment it refers to today.
	loc    *time.Location
	topics topics
	names  map[string]string
	slugs  map[string]string
	log    *logrus.Entry

	cm *autopaho.ConnectionManager

	mu sync.RWMutex
	// commandIndex maps a command topic back to the attribute it belongs to.
	// Topic segments are slugged and cannot be reversed, so the mapping is
	// kept here and refreshed on every publish.
	commandIndex map[string]uuid.UUID
}

func New(db *ent.Client, raw *sql.DB, dsn string, cfg config.MqttConfig, log *logrus.Entry) *Publisher {
	return &Publisher{
		db:           db,
		raw:          raw,
		dsn:          dsn,
		cfg:          cfg,
		topics:       topics{discoveryPrefix: cfg.DiscoveryPrefix, prefix: cfg.TopicPrefix},
		names:        map[string]string{},
		log:          log,
		commandIndex: map[string]uuid.UUID{},
	}
}

// Run connects and keeps publishing until ctx is cancelled.
func (p *Publisher) Run(ctx context.Context) error {
	u, err := url.Parse(p.cfg.BrokerURL)
	if err != nil {
		return fmt.Errorf("parse broker url: %w", err)
	}

	clientCfg := autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{u},
		KeepAlive:                     20,
		CleanStartOnInitialConnection: true,
		SessionExpiryInterval:         60,
		ConnectUsername:               p.cfg.Username,
		ConnectPassword:               []byte(p.cfg.Password),
		// Entities go unavailable rather than keeping a stale value when this
		// process dies.
		WillMessage: &paho.WillMessage{
			Topic:   p.topics.availability(),
			Payload: []byte(payloadNotAvailable),
			QoS:     1,
			Retain:  true,
		},
		OnConnectionUp: func(cm *autopaho.ConnectionManager, _ *paho.Connack) {
			if err := p.onConnected(ctx, cm); err != nil {
				p.log.WithError(err).Error("mqtt: initial publish failed")
			}
		},
		OnConnectError: func(err error) {
			p.log.WithError(err).Warn("mqtt: connection error")
		},
		ClientConfig: paho.ClientConfig{
			ClientID: p.cfg.ClientID,
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){
				func(pr paho.PublishReceived) (bool, error) {
					p.handleMessage(ctx, pr.Packet)
					return true, nil
				},
			},
			OnClientError: func(err error) {
				p.log.WithError(err).Warn("mqtt: client error")
			},
		},
	}

	cm, err := autopaho.NewConnection(ctx, clientCfg)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	p.cm = cm

	if err := cm.AwaitConnection(ctx); err != nil {
		return fmt.Errorf("await connection: %w", err)
	}
	p.log.WithField("broker", p.cfg.BrokerURL).Info("mqtt: connected")

	// Changes made on other replicas arrive here.
	go p.listen(ctx, p.dsn)
	// Safety net for a notification that was lost while reconnecting.
	go p.periodicReconcile(ctx)
	// A read-only time is published as a moment on today's date, so it has to
	// be rewritten once the date changes.
	go p.midnightReconcile(ctx)

	<-ctx.Done()

	// Say goodbye properly so entities do not sit unavailable after a planned
	// shutdown of the broker connection.
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.publish(shutdown, p.topics.availability(), []byte(payloadNotAvailable), true)
	return cm.Disconnect(shutdown)
}

func (p *Publisher) onConnected(ctx context.Context, cm *autopaho.ConnectionManager) error {
	if _, err := cm.Subscribe(ctx, &paho.Subscribe{
		Subscriptions: []paho.SubscribeOptions{
			{Topic: p.topics.haStatus(), QoS: 1},
			{Topic: p.topics.commandWildcard(), QoS: 1},
		},
	}); err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}

	if err := p.publish(ctx, p.topics.availability(), []byte(payloadAvailable), true); err != nil {
		return fmt.Errorf("availability: %w", err)
	}
	return p.Reconcile(ctx)
}

// Reconcile republishes the full picture: discovery and state for everything
// exposed, and retraction for everything that is not. Run on start, and again
// whenever Home Assistant announces it is back.
func (p *Publisher) Reconcile(ctx context.Context) error {
	// Device names live in the users table, filled by the Home Assistant sync.
	p.refreshNames(ctx)

	all, err := p.db.Attribute.Query().All(ctx)
	if err != nil {
		return fmt.Errorf("load attributes: %w", err)
	}

	var exposed int
	for _, a := range all {
		if a.Exposed {
			if err := p.PublishAttribute(ctx, a); err != nil {
				p.log.WithError(err).WithField("attribute", a.AttributeName).
					Error("mqtt: publish failed")
				continue
			}
			exposed++
			continue
		}
		if err := p.RetractAttribute(ctx, a); err != nil {
			p.log.WithError(err).WithField("attribute", a.AttributeName).
				Warn("mqtt: retract failed")
		}
	}
	p.log.WithFields(logrus.Fields{"total": len(all), "exposed": exposed}).
		Info("mqtt: reconciled")
	return nil
}

// PublishAttribute sends discovery and state for one attribute and clears any
// config left behind under another component.
func (p *Publisher) PublishAttribute(ctx context.Context, a *ent.Attribute) error {
	k := resolveKind(a)
	if a.Writable && !writableSupported(k) {
		p.log.WithField("attribute", a.AttributeName).
			Warn("mqtt: writable is not supported for a JSON value, publishing read-only")
	}

	c, cfg := buildDiscovery(a, p.deviceName(a.UserID), p.userSlug(a.UserID), p.topics)

	payload, err := jsonMarshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal discovery: %w", err)
	}
	if err := p.publish(ctx, p.topics.discovery(c, a.UserID, a.AttributeName), payload, true); err != nil {
		return fmt.Errorf("publish discovery: %w", err)
	}

	state, err := envelope(a)
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	if err := p.publish(ctx, p.topics.state(a.UserID, a.AttributeName), state, true); err != nil {
		return fmt.Errorf("publish state: %w", err)
	}

	// Changing value_type or writable moves the entity to a different
	// component, and the previous config would otherwise linger as a zombie
	// entity that never updates.
	p.retractOthers(ctx, a, c)

	cmdTopic := p.topics.command(a.UserID, a.AttributeName)
	p.mu.Lock()
	if cfg["command_topic"] != nil {
		p.commandIndex[cmdTopic] = a.ID
	} else {
		delete(p.commandIndex, cmdTopic)
	}
	p.mu.Unlock()
	return nil
}

// RetractAttribute removes every entity this attribute may have created and
// clears its retained state.
func (p *Publisher) RetractAttribute(ctx context.Context, a *ent.Attribute) error {
	return p.retractKey(ctx, a.UserID, a.AttributeName)
}

// retractKey works from the topic coordinates alone, so a row that is already
// gone from the database can still be cleaned up.
func (p *Publisher) retractKey(ctx context.Context, userID, attrName string) error {
	for _, c := range allComponents {
		if err := p.publish(ctx, p.topics.discovery(c, userID, attrName), nil, true); err != nil {
			return err
		}
	}
	p.mu.Lock()
	delete(p.commandIndex, p.topics.command(userID, attrName))
	p.mu.Unlock()
	return p.publish(ctx, p.topics.state(userID, attrName), nil, true)
}

// periodicReconcile covers the gap left by a dropped notification: cheap
// enough at this scale, and it keeps a restarted broker in sync.
func (p *Publisher) periodicReconcile(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := p.Reconcile(ctx); err != nil {
				p.log.WithError(err).Warn("mqtt: periodic reconcile failed")
			}
		}
	}
}

// midnightReconcile republishes everything shortly after midnight UTC.
// Without it a read-only time attribute keeps pointing at yesterday: its state
// is retained, and nothing else would touch it until the value itself changes.
func (p *Publisher) midnightReconcile(ctx context.Context) {
	for {
		now := time.Now().UTC()
		// Half a minute past, so a clock that is slightly ahead still lands on
		// the new date.
		next := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 30, 0, time.UTC).
			AddDate(0, 0, 1)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if err := p.Reconcile(ctx); err != nil {
				p.log.WithError(err).Warn("mqtt: midnight reconcile failed")
			}
		}
	}
}

func (p *Publisher) retractOthers(ctx context.Context, a *ent.Attribute, keep Component) {
	for _, c := range allComponents {
		if c == keep {
			continue
		}
		if err := p.publish(ctx, p.topics.discovery(c, a.UserID, a.AttributeName), nil, true); err != nil {
			p.log.WithError(err).Debug("mqtt: stale config retraction failed")
		}
	}
}

func (p *Publisher) handleMessage(ctx context.Context, msg *paho.Publish) {
	if msg.Topic == p.topics.haStatus() {
		if string(msg.Payload) == payloadAvailable {
			p.log.Info("mqtt: home assistant is back, republishing discovery")
			if err := p.Reconcile(ctx); err != nil {
				p.log.WithError(err).Error("mqtt: reconcile after HA restart failed")
			}
		}
		return
	}
	if err := p.handleCommand(ctx, msg); err != nil {
		p.log.WithError(err).WithField("topic", msg.Topic).Warn("mqtt: command rejected")
	}
}

func (p *Publisher) handleCommand(ctx context.Context, msg *paho.Publish) error {
	p.mu.RLock()
	id, ok := p.commandIndex[msg.Topic]
	p.mu.RUnlock()
	if !ok {
		return fmt.Errorf("no writable attribute behind this topic")
	}

	a, err := p.db.Attribute.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("load attribute: %w", err)
	}
	next, err := applyCommand(a, msg.Payload)
	if err != nil {
		return err
	}

	updated, err := p.db.Attribute.UpdateOneID(a.ID).SetJSONValue(next).Save(WithoutPublish(ctx))
	if err != nil {
		return fmt.Errorf("store value: %w", err)
	}
	p.log.WithFields(logrus.Fields{
		"attribute": updated.AttributeName,
		"user":      updated.UserID,
	}).Info("mqtt: attribute updated from home assistant")

	// Publishing state only now is what makes optimistic:false honest.
	state, err := envelope(updated)
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	return p.publish(ctx, p.topics.state(updated.UserID, updated.AttributeName), state, true)
}

// PublishByID is the entry point for the ent hooks: it reloads the attribute
// and mirrors whatever it now says.
func (p *Publisher) PublishByID(ctx context.Context, id uuid.UUID) error {
	a, err := p.db.Attribute.Query().Where(attribute.ID(id)).Only(ctx)
	if err != nil {
		return err
	}
	if !a.Exposed {
		return p.RetractAttribute(ctx, a)
	}
	return p.PublishAttribute(ctx, a)
}

func jsonMarshal(v interface{}) ([]byte, error) { return json.Marshal(v) }

func (p *Publisher) publish(ctx context.Context, topic string, payload []byte, retain bool) error {
	if p.cm == nil {
		return fmt.Errorf("not connected")
	}
	_, err := p.cm.Publish(ctx, &paho.Publish{
		Topic:   topic,
		Payload: payload,
		QoS:     1,
		Retain:  retain,
	})
	return err
}

// refreshNames reloads the user_id -> display name lookup.
func (p *Publisher) refreshNames(ctx context.Context) {
	users, err := p.db.User.Query().All(ctx)
	if err != nil {
		p.log.WithError(err).Warn("mqtt: cannot load user names, falling back to ids")
		return
	}
	names := make(map[string]string, len(users))
	slugs := make(map[string]string, len(users))
	for _, u := range users {
		if u.DisplayName != "" {
			names[u.ExternalID] = u.DisplayName
		}
		if u.Slug != "" {
			slugs[u.ExternalID] = u.Slug
		}
	}
	p.mu.Lock()
	p.names = names
	p.slugs = slugs
	p.mu.Unlock()
}

// deviceName falls back to the raw Home Assistant user id when the user is not
// known yet, so an attribute is still published.
func (p *Publisher) deviceName(userID string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if n, ok := p.names[userID]; ok && n != "" {
		return n
	}
	return userID
}

// userSlug is empty when the user has not been synced from Home Assistant:
// then HA picks the entity id itself, as it did before.
func (p *Publisher) userSlug(userID string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.slugs[userID]
}
