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
	"github.com/davehornigan/hassio-attributes/ent/attributevalue"
	"github.com/davehornigan/hassio-attributes/internal/attrs"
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

	// Values, with their attributes alongside: a person without a value for
	// an attribute simply does not have it, and nothing is published for
	// them.
	all, err := p.db.AttributeValue.Query().WithAttribute().All(ctx)
	if err != nil {
		return fmt.Errorf("load attribute values: %w", err)
	}

	var exposed int
	for _, v := range all {
		h, err := hold(v)
		if err != nil {
			p.log.WithError(err).Error("mqtt: publish failed")
			continue
		}
		if attrs.Exposed(h.v, h.a) {
			if err := p.PublishValue(ctx, h); err != nil {
				p.log.WithError(err).WithField("attribute", h.name()).
					Error("mqtt: publish failed")
				continue
			}
			exposed++
			continue
		}
		if err := p.retractKey(ctx, h.userID(), h.name()); err != nil {
			p.log.WithError(err).WithField("attribute", h.name()).
				Warn("mqtt: retract failed")
		}
	}
	p.log.WithFields(logrus.Fields{"total": len(all), "exposed": exposed}).
		Info("mqtt: reconciled")
	return nil
}

// PublishValue sends discovery and state for one person's copy of an
// attribute and clears any config left behind under another component.
func (p *Publisher) PublishValue(ctx context.Context, h held) error {
	k := resolveKind(h)
	if attrs.Writable(h.v, h.a) && !writableSupported(k) {
		p.log.WithField("attribute", h.name()).
			Warn("mqtt: writable is not supported for a JSON value, publishing read-only")
	}

	userID, name := h.userID(), h.name()
	c, cfg := buildDiscovery(h, p.deviceName(userID), p.userSlug(userID), p.topics)

	payload, err := jsonMarshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal discovery: %w", err)
	}
	if err := p.publish(ctx, p.topics.discovery(c, userID, name), payload, true); err != nil {
		return fmt.Errorf("publish discovery: %w", err)
	}

	state, err := envelope(h)
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	if err := p.publish(ctx, p.topics.state(userID, name), state, true); err != nil {
		return fmt.Errorf("publish state: %w", err)
	}

	// Changing writable moves the entity to a different component, and the
	// previous config would otherwise linger as a zombie entity that never
	// updates.
	p.retractOthers(ctx, userID, name, c)

	cmdTopic := p.topics.command(userID, name)
	p.mu.Lock()
	if cfg["command_topic"] != nil {
		p.commandIndex[cmdTopic] = h.v.ID
	} else {
		delete(p.commandIndex, cmdTopic)
	}
	p.mu.Unlock()
	return nil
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

func (p *Publisher) retractOthers(ctx context.Context, userID, name string, keep Component) {
	for _, c := range allComponents {
		if c == keep {
			continue
		}
		if err := p.publish(ctx, p.topics.discovery(c, userID, name), nil, true); err != nil {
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

	v, err := p.db.AttributeValue.Query().Where(attributevalue.ID(id)).WithAttribute().Only(ctx)
	if err != nil {
		return fmt.Errorf("load attribute value: %w", err)
	}
	h, err := hold(v)
	if err != nil {
		return err
	}
	next, err := applyCommand(h, msg.Payload)
	if err != nil {
		return err
	}

	updated, err := p.db.AttributeValue.UpdateOneID(v.ID).SetJSONValue(next).Save(WithoutPublish(ctx))
	if err != nil {
		return fmt.Errorf("store value: %w", err)
	}
	// The update returns the row without its edges; the attribute has not
	// changed, so it is carried over rather than read again.
	updated.Edges.Attribute = h.a
	h.v = updated

	p.log.WithFields(logrus.Fields{
		"attribute": h.name(),
		"user":      h.userID(),
	}).Info("mqtt: attribute updated from home assistant")

	// Publishing state only now is what makes optimistic:false honest.
	state, err := envelope(h)
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	return p.publish(ctx, p.topics.state(h.userID(), h.name()), state, true)
}

// PublishByID is the entry point for the ent hooks: it reloads one person's
// copy of an attribute and mirrors whatever it now says.
func (p *Publisher) PublishByID(ctx context.Context, id uuid.UUID) error {
	v, err := p.db.AttributeValue.Query().Where(attributevalue.ID(id)).WithAttribute().Only(ctx)
	if err != nil {
		return err
	}
	h, err := hold(v)
	if err != nil {
		return err
	}
	if !attrs.Exposed(h.v, h.a) {
		return p.retractKey(ctx, h.userID(), h.name())
	}
	return p.PublishValue(ctx, h)
}

// PublishAttribute republishes every copy of one attribute. A change to the
// description — an icon, a bound, the house rule on exposure — reaches as
// many entities as there are people holding it, which is the point of the
// description living in one row.
func (p *Publisher) PublishAttribute(ctx context.Context, attrID uuid.UUID) error {
	values, err := p.db.AttributeValue.Query().
		Where(attributevalue.AttributeID(attrID)).
		WithAttribute().
		All(ctx)
	if err != nil {
		return err
	}
	for _, v := range values {
		h, err := hold(v)
		if err != nil {
			return err
		}
		if !attrs.Exposed(h.v, h.a) {
			if err := p.retractKey(ctx, h.userID(), h.name()); err != nil {
				return err
			}
			continue
		}
		if err := p.PublishValue(ctx, h); err != nil {
			return err
		}
	}
	return nil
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
