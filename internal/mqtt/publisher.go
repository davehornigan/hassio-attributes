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
	// publishes says, per person, whether anything of theirs goes to Home
	// Assistant. Off for anybody not in the users table: they have not been
	// synced, and undecided means off.
	publishes map[string]bool
	log       *logrus.Entry

	cm *autopaho.ConnectionManager

	mu sync.RWMutex
	// commandIndex maps a command topic back to the attribute it belongs to.
	// Topic segments are slugged and cannot be reversed, so the mapping is
	// kept here and refreshed on every publish.
	commandIndex map[string]commandTarget
	// live is every person-and-attribute pair this process has published a
	// config for. Retracting is eight messages per pair, one per component,
	// so it is only worth sending for a pair that was really out there.
	live map[string]bool
	// swept says the first reconcile has run. Until it has, nothing is known
	// about what a previous process left in the broker, so that one pass
	// retracts every pair that should not exist.
	swept bool
}

// commandTarget is the person and the attribute behind a command topic.
//
// Not a value id: a person who has no value of their own is still published
// the attribute's default, and their entity is writable like everybody
// else's. The first command from Home Assistant is what creates their row.
type commandTarget struct {
	user string
	attr uuid.UUID
}

func New(db *ent.Client, raw *sql.DB, dsn string, cfg config.MqttConfig, log *logrus.Entry) *Publisher {
	return &Publisher{
		db:           db,
		raw:          raw,
		dsn:          dsn,
		cfg:          cfg,
		topics:       topics{discoveryPrefix: cfg.DiscoveryPrefix, prefix: cfg.TopicPrefix},
		names:        map[string]string{},
		publishes:    map[string]bool{},
		log:          log,
		commandIndex: map[string]commandTarget{},
		live:         map[string]bool{},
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

	definitions, err := p.db.Attribute.Query().All(ctx)
	if err != nil {
		return fmt.Errorf("load attributes: %w", err)
	}
	values, err := p.db.AttributeValue.Query().All(ctx)
	if err != nil {
		return fmt.Errorf("load attribute values: %w", err)
	}

	own := make(map[string]*ent.AttributeValue, len(values))
	holders := make([]string, 0, len(values))
	for _, v := range values {
		own[pairKey(v.UserID, v.AttributeID)] = v
		holders = append(holders, v.UserID)
	}
	people := p.everyone(ctx, holders...)

	var published, exposed int
	for _, a := range definitions {
		for _, userID := range people {
			v := own[pairKey(userID, a.ID)]
			// Nothing of their own and nothing to stand in for it: this
			// person has no entity for this attribute. Retracted only if
			// this process published one, or if nothing is known yet about
			// what an earlier one left behind.
			if v == nil && !hasDefault(a) {
				if p.wasLive(userID, a.Name) {
					if err := p.retractKey(ctx, userID, a.Name); err != nil {
						p.log.WithError(err).WithField("attribute", a.Name).
							Warn("mqtt: retract failed")
					}
				}
				continue
			}
			published++
			h := held{user: userID, a: a, v: v}
			if !p.publishesTo(userID) || !attrs.Exposed(h.v, h.a) {
				if err := p.retractKey(ctx, userID, a.Name); err != nil {
					p.log.WithError(err).WithField("attribute", a.Name).
						Warn("mqtt: retract failed")
				}
				continue
			}
			if err := p.PublishValue(ctx, h); err != nil {
				p.log.WithError(err).WithField("attribute", a.Name).
					Error("mqtt: publish failed")
				continue
			}
			exposed++
		}
	}
	p.mu.Lock()
	p.swept = true
	p.mu.Unlock()

	p.log.WithFields(logrus.Fields{
		"attributes": len(definitions),
		"values":     len(values),
		"total":      published,
		"exposed":    exposed,
	}).Info("mqtt: reconciled")
	return nil
}

func pairKey(userID string, attrID uuid.UUID) string { return userID + "\x00" + attrID.String() }

func topicKey(userID, attrName string) string { return userID + "\x00" + attrName }

// wasLive says whether retracting this pair is worth the messages: either
// this process published it, or the first reconcile has not run yet and the
// broker may still hold what an earlier process left.
func (p *Publisher) wasLive(userID, attrName string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return !p.swept || p.live[topicKey(userID, attrName)]
}

// publishesTo says whether this person is published at all. Read from the
// users table on every reconcile, and refreshed when their row changes.
func (p *Publisher) publishesTo(userID string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.publishes[userID]
}

// mirror puts out what this person now has of this attribute, or takes the
// entity away when it is not published to them — because they are not
// published at all, or because this attribute is not.
func (p *Publisher) mirror(ctx context.Context, h held) error {
	if !p.publishesTo(h.userID()) || !attrs.Exposed(h.v, h.a) {
		return p.retractKey(ctx, h.userID(), h.name())
	}
	return p.PublishValue(ctx, h)
}

// SyncUser republishes everything this person has, or takes all of it away.
//
// Turning the switch off is what makes this more than a loop: every entity
// of theirs has to leave Home Assistant, including the ones standing in for
// values they never set, and nothing in the attributes themselves changed to
// say so.
func (p *Publisher) SyncUser(ctx context.Context, userID string) error {
	p.refreshNames(ctx)

	definitions, err := p.db.Attribute.Query().All(ctx)
	if err != nil {
		return err
	}
	values, err := p.db.AttributeValue.Query().
		Where(attributevalue.UserID(userID)).
		All(ctx)
	if err != nil {
		return err
	}
	own := make(map[uuid.UUID]*ent.AttributeValue, len(values))
	for _, v := range values {
		own[v.AttributeID] = v
	}

	published := p.publishesTo(userID)
	for _, a := range definitions {
		v := own[a.ID]
		if v == nil && !hasDefault(a) {
			continue
		}
		if !published {
			// Nothing of theirs stays behind: an entity left in Home
			// Assistant would keep its last state forever, looking live.
			if !p.wasLive(userID, a.Name) {
				continue
			}
			if err := p.retractKey(ctx, userID, a.Name); err != nil {
				return err
			}
			continue
		}
		if err := p.mirror(ctx, held{user: userID, a: a, v: v}); err != nil {
			return err
		}
	}
	if !published {
		p.log.WithField("user", userID).
			Info("mqtt: person is not published, their entities have been retracted")
	}
	return nil
}

// SyncPair republishes what one person has of one attribute, whatever that
// now is: their own value, the attribute's default standing in for it, or
// nothing at all.
func (p *Publisher) SyncPair(ctx context.Context, userID string, attrID uuid.UUID) error {
	h, err := p.heldBy(ctx, userID, attrID)
	if err != nil {
		return err
	}
	if !h.own() && !hasDefault(h.a) {
		return p.retractKey(ctx, userID, h.name())
	}
	return p.mirror(ctx, h)
}

// SyncAttribute republishes one attribute for everybody.
//
// A change to the description — an icon, a bound, the house rule on exposure
// — reaches as many entities as there are people holding it. A change to the
// default reaches further still: everybody without a value of their own
// either gains an entity or loses the one that was standing in.
func (p *Publisher) SyncAttribute(ctx context.Context, attrID uuid.UUID) error {
	a, err := p.db.Attribute.Get(ctx, attrID)
	if err != nil {
		return err
	}
	values, err := p.db.AttributeValue.Query().
		Where(attributevalue.AttributeID(attrID)).
		All(ctx)
	if err != nil {
		return err
	}
	own := make(map[string]*ent.AttributeValue, len(values))
	holders := make([]string, 0, len(values))
	for _, v := range values {
		own[v.UserID] = v
		holders = append(holders, v.UserID)
	}

	for _, userID := range p.everyone(ctx, holders...) {
		v := own[userID]
		if v == nil && !hasDefault(a) {
			if !p.wasLive(userID, a.Name) {
				continue
			}
			if err := p.retractKey(ctx, userID, a.Name); err != nil {
				return err
			}
			continue
		}
		if err := p.mirror(ctx, held{user: userID, a: a, v: v}); err != nil {
			return err
		}
	}
	return nil
}

// everyone is every person an attribute can reach: those Home Assistant has
// synced, plus anybody already holding a value who is not among them, so a
// value written for an unsynced id is still published.
func (p *Publisher) everyone(ctx context.Context, also ...string) []string {
	users, err := p.db.User.Query().All(ctx)
	if err != nil {
		p.log.WithError(err).Warn("mqtt: cannot load users, publishing only to people holding a value")
	}
	seen := make(map[string]bool, len(users)+len(also))
	people := make([]string, 0, len(users)+len(also))
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		people = append(people, id)
	}
	for _, u := range users {
		add(u.ExternalID)
	}
	for _, id := range also {
		add(id)
	}
	return people
}

// PublishValue sends discovery and state for one person's copy of an
// attribute and clears any config left behind under another component.
func (p *Publisher) PublishValue(ctx context.Context, h held) error {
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

	p.mu.Lock()
	p.live[topicKey(userID, name)] = true
	p.mu.Unlock()

	cmdTopic := p.topics.command(userID, name)
	p.mu.Lock()
	if cfg["command_topic"] != nil {
		p.commandIndex[cmdTopic] = commandTarget{user: h.userID(), attr: h.a.ID}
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
	delete(p.live, topicKey(userID, attrName))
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
	target, ok := p.commandIndex[msg.Topic]
	p.mu.RUnlock()
	if !ok {
		return fmt.Errorf("no writable attribute behind this topic")
	}

	h, err := p.heldBy(ctx, target.user, target.attr)
	if err != nil {
		return err
	}
	next, err := applyCommand(h, msg.Payload)
	if err != nil {
		return err
	}

	// A person who was following the attribute's default now has an opinion,
	// so this is the write that gives them a row of their own. Publishing is
	// suppressed on the write and done by hand below, which is what makes
	// optimistic:false honest.
	if h.own() {
		updated, err := p.db.AttributeValue.UpdateOneID(h.v.ID).SetJSONValue(next).Save(WithoutPublish(ctx))
		if err != nil {
			return fmt.Errorf("store value: %w", err)
		}
		// The update returns the row without its edges; the attribute has
		// not changed, so it is carried over rather than read again.
		updated.Edges.Attribute = h.a
		h.v = updated
	} else {
		created, err := p.db.AttributeValue.Create().
			SetUserID(h.userID()).
			SetAttributeID(h.a.ID).
			SetJSONValue(next).
			Save(WithoutPublish(ctx))
		if err != nil {
			return fmt.Errorf("store value: %w", err)
		}
		created.Edges.Attribute = h.a
		h.v = created
		p.log.WithFields(logrus.Fields{
			"attribute": h.name(),
			"user":      h.userID(),
		}).Info("mqtt: person now holds a value of their own, written from home assistant")
	}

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

// heldBy reads what one person has of one attribute: their own value, or the
// attribute standing in for it with its default.
func (p *Publisher) heldBy(ctx context.Context, userID string, attrID uuid.UUID) (held, error) {
	a, err := p.db.Attribute.Get(ctx, attrID)
	if err != nil {
		return held{}, fmt.Errorf("load attribute: %w", err)
	}
	v, err := p.db.AttributeValue.Query().
		Where(attributevalue.UserID(userID), attributevalue.AttributeID(attrID)).
		Only(ctx)
	switch {
	case err == nil:
		v.Edges.Attribute = a
		return held{user: userID, a: a, v: v}, nil
	case ent.IsNotFound(err):
		return standIn(userID, a), nil
	default:
		return held{}, fmt.Errorf("load attribute value: %w", err)
	}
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
	return p.mirror(ctx, h)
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
	publishes := make(map[string]bool, len(users))
	for _, u := range users {
		if u.DisplayName != "" {
			names[u.ExternalID] = u.DisplayName
		}
		if u.Slug != "" {
			slugs[u.ExternalID] = u.Slug
		}
		publishes[u.ExternalID] = u.Exposed
	}
	p.mu.Lock()
	p.names = names
	p.slugs = slugs
	p.publishes = publishes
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
