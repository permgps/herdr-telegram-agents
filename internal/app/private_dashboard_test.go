package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/permgps/herdr-telegram-agents/internal/app"
	"github.com/permgps/herdr-telegram-agents/internal/domain"
)

func TestPrivateOverviewScopedAndRevoked(t *testing.T) {
	f := newPrivateFixture(t, domain.ShareRead)
	ctx := context.Background()
	r := &app.PrivateReconciler{Sharing: f.s, Telegram: f.tg, Agent: f.s.Agent, Now: f.s.Now}
	d := app.NewPrivateDashboard(f.p, r, "example_bot", nil)
	f.p.Dashboard = d
	f.p.Overview = d.Handle
	if err := d.Refresh(ctx, 10, true); err != nil {
		t.Fatal(err)
	}
	st, _ := f.s.Snapshot()
	message := st.Dashboards[10]
	text := f.tg.Destination(10).Text(message.MessageID)
	if !strings.Contains(text, "agent") || strings.Contains(text, "t.me/c/") {
		t.Fatalf("overview: %s", text)
	}
	if err := f.s.ChangeState(ctx, f.g.ID, f.g.Revision, domain.GrantRevoked, f.now); err != nil {
		t.Fatal(err)
	}
	if err := d.Refresh(ctx, 10, false); err != nil {
		t.Fatal(err)
	}
	text = f.tg.Destination(10).Text(message.MessageID)
	if strings.Contains(text, "mirror_") || !strings.Contains(text, "No active grants") {
		t.Fatal("revoked agent still listed")
	}
	if len(f.tg.Destination(11).Sent()) != 0 {
		t.Fatal("overview crossed recipients")
	}
}

func TestPrivateAliasDoesNotRenameOwner(t *testing.T) {
	f := newPrivateFixture(t, domain.ShareRead)
	ctx := context.Background()
	r := &app.PrivateReconciler{Sharing: f.s, Telegram: f.tg, Agent: f.s.Agent, Now: f.s.Now}
	d := app.NewPrivateDashboard(f.p, r, "bot", nil)
	handled, err := d.Local(ctx, domain.PrivateMessage{Contact: domain.PrivateContact{ActorID: 10}, Address: f.origin.Address, Text: "/alias My agent"})
	if !handled || err != nil {
		t.Fatal(err)
	}
	st, _ := f.s.Snapshot()
	if st.Mirrors[f.g.ID].Preferences.Alias != "My agent" {
		t.Fatal("alias not saved")
	}
	if len(f.h.Renames()) != 0 {
		t.Fatal("private alias renamed owner agent")
	}
}

// TestPrivateMessageOutsideAgentTopicIsAnswered: outside an agent's topic
// the bot used to edit only the pinned overview, which looks like a dead bot.
func TestPrivateMessageOutsideAgentTopicIsAnswered(t *testing.T) {
	const notSent = "Not sent to an agent"
	file := &domain.TopicAttachment{FileID: "f", Name: "a.txt", Size: 1}
	for _, tc := range []struct {
		name, place, text string
		file              *domain.TopicAttachment
		notSent           bool
	}{
		{"start in the chat", "chat", "/start", nil, false},
		{"agents in the chat", "chat", "/agents", nil, false},
		{"status in the chat", "chat", "/status", nil, false},
		{"screen in the chat", "chat", "/screen", nil, true},
		{"prompt in the chat", "chat", "fix the build", nil, true},
		{"file in the chat", "chat", "", file, true},
		{"agents in the overview", "overview", "/agents@example_bot", nil, false},
		{"prompt in the overview", "overview", "fix the build", nil, true},
		{"start in the agent topic", "agent", "/start", nil, false},
		{"agents in the agent topic", "agent", "/agents", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPrivateFixture(t, domain.ShareControl)
			ctx := context.Background()
			r := &app.PrivateReconciler{Sharing: f.s, Telegram: f.tg, Agent: f.s.Agent, Now: f.s.Now}
			d := app.NewPrivateDashboard(f.p, r, "example_bot", nil)
			f.p.Dashboard, f.p.Overview = d, d.Handle
			if err := d.Refresh(ctx, 10, true); err != nil {
				t.Fatal(err)
			}
			st, _ := f.s.Snapshot()
			address := map[string]domain.TopicAddress{"chat": {ChatID: 10}, "overview": st.ServiceTopics[10], "agent": f.origin.Address}[tc.place]
			chat := f.tg.Destination(10)
			before := len(chat.Sent())
			if err := f.p.Handle(ctx, domain.PrivateMessage{Contact: domain.PrivateContact{ActorID: 10, ChatID: 10}, Address: address, MessageID: 900, Text: tc.text, Attachment: tc.file}); err != nil {
				t.Fatal(err)
			}
			posts := chat.Sent()[before:]
			if len(posts) != 1 {
				t.Fatalf("answers = %d, want 1", len(posts))
			}
			got := posts[0]
			if got.ThreadID != address.ThreadID || got.ReplyTo != 900 {
				t.Fatalf("answer went to thread %d, reply to %d", got.ThreadID, got.ReplyTo)
			}
			if !got.HTML || !strings.Contains(got.Text, "agent · control · idle") || !strings.Contains(got.Text, "start=mirror_") {
				t.Fatalf("answer does not list the agent with its link: %q", got.Text)
			}
			if strings.Contains(got.Text, notSent) != tc.notSent {
				t.Fatalf("not-sent warning, want %t: %q", tc.notSent, got.Text)
			}
			if len(f.h.Prompts())+len(f.h.Keys()) != 0 {
				t.Fatal("message reached the agent")
			}
		})
	}
}

// TestPrivateMessageWithoutGrantIsAnsweredOnce: with nothing shared the one
// answer says so and does not send the recipient to a topic.
func TestPrivateMessageWithoutGrantIsAnsweredOnce(t *testing.T) {
	for _, overview := range []bool{false, true} {
		f := newPrivateFixture(t, domain.ShareRead)
		ctx := context.Background()
		r := &app.PrivateReconciler{Sharing: f.s, Telegram: f.tg, Agent: f.s.Agent, Now: f.s.Now}
		d := app.NewPrivateDashboard(f.p, r, "example_bot", nil)
		f.p.Dashboard, f.p.Overview = d, d.Handle
		if overview {
			if err := d.Refresh(ctx, 10, true); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.s.ChangeState(ctx, f.g.ID, f.g.Revision, domain.GrantRevoked, f.now); err != nil {
			t.Fatal(err)
		}
		chat := f.tg.Destination(10)
		before := len(chat.Sent())
		if err := f.p.Handle(ctx, domain.PrivateMessage{Contact: domain.PrivateContact{ActorID: 10, ChatID: 10}, Address: domain.TopicAddress{ChatID: 10}, MessageID: 900, Text: "hello"}); err != nil {
			t.Fatal(err)
		}
		posts := chat.Sent()[before:]
		if len(posts) != 1 || !strings.Contains(posts[0].Text, "No active grants") || strings.Contains(posts[0].Text, "mirror_") {
			t.Fatalf("overview=%t: answers = %+v", overview, posts)
		}
	}
}

// TestPrivateAlbumOutsideAgentTopicIsAnsweredOnce: the files of an album
// arrive as separate messages.
func TestPrivateAlbumOutsideAgentTopicIsAnsweredOnce(t *testing.T) {
	f := newPrivateFixture(t, domain.ShareControl)
	ctx := context.Background()
	r := &app.PrivateReconciler{Sharing: f.s, Telegram: f.tg, Agent: f.s.Agent, Now: f.s.Now}
	d := app.NewPrivateDashboard(f.p, r, "example_bot", nil)
	f.p.Dashboard, f.p.Overview = d, d.Handle
	if err := d.Refresh(ctx, 10, true); err != nil {
		t.Fatal(err)
	}
	chat := f.tg.Destination(10)
	before := len(chat.Sent())
	for i, group := range []string{"one", "one", "one", "two"} {
		if err := f.p.Handle(ctx, domain.PrivateMessage{Contact: domain.PrivateContact{ActorID: 10, ChatID: 10}, Address: domain.TopicAddress{ChatID: 10}, MessageID: 900 + i, Attachment: &domain.TopicAttachment{FileID: "f", GroupID: group}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(chat.Sent()) - before; got != 2 {
		t.Fatalf("answers to two albums = %d, want 2", got)
	}
}

// TestPrivateMessageInUnlinkedTopicIsAnswered: a message in the chat root
// makes Telegram open a topic of its own, and a topic whose access ended keeps
// the agent's name. Both answers must lead to the live topic.
func TestPrivateMessageInUnlinkedTopicIsAnswered(t *testing.T) {
	f := newPrivateFixture(t, domain.ShareControl)
	ctx := context.Background()
	r := &app.PrivateReconciler{Sharing: f.s, Telegram: f.tg, Agent: f.s.Agent, Now: f.s.Now}
	d := app.NewPrivateDashboard(f.p, r, "example_bot", nil)
	f.p.Dashboard, f.p.Overview = d, d.Handle
	if err := f.s.ChangeState(ctx, f.g.ID, f.g.Revision, domain.GrantRevoked, f.now); err != nil {
		t.Fatal(err)
	}
	f.agent.Key = domain.Key{PaneID: "p", TerminalID: "t2", SessionDigest: "digest2"}
	g, err := f.s.Grant(ctx, app.GrantRequest{RecipientID: 10, Key: f.agent.Key, Role: domain.ShareControl, Bot: domain.BotIdentity{ID: 42, HasTopicsEnabled: true}}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Grant(ctx, g); err != nil {
		t.Fatal(err)
	}
	if err := d.Refresh(ctx, 10, true); err != nil {
		t.Fatal(err)
	}
	chat := f.tg.Destination(10)
	own, err := chat.CreateTopic(ctx, "hi", domain.StatusIdle)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := f.s.Snapshot()
	link := "start=mirror_" + st.Mirrors[g.ID].NavigationID
	for name, address := range map[string]domain.TopicAddress{"own topic": {ChatID: 10, ThreadID: own.ThreadID}, "ended topic": f.origin.Address} {
		for _, text := range []string{"fix the build", "/screen"} {
			before := len(chat.Sent())
			if err := f.p.Handle(ctx, domain.PrivateMessage{Contact: domain.PrivateContact{ActorID: 10, ChatID: 10}, Address: address, MessageID: 900, Text: text}); err != nil {
				t.Fatal(err)
			}
			posts := chat.Sent()[before:]
			if len(posts) != 1 || posts[0].ThreadID != address.ThreadID || !strings.Contains(posts[0].Text, "Not sent to an agent") || !strings.Contains(posts[0].Text, link) {
				t.Errorf("%s, %q: answers = %+v", name, text, posts)
			}
		}
	}
	if len(f.h.Prompts()) != 0 {
		t.Fatal("message reached the agent")
	}
}

type countingMenus struct{ calls int }

func (m *countingMenus) RegisterPrivateCommands(context.Context, int64, []string) error {
	m.calls++
	return nil
}

// TestPrivateDashboardRegistersMenuOnce: every private message refreshes the
// overview; the chat menu (setMyCommands) is published only when it changes.
func TestPrivateDashboardRegistersMenuOnce(t *testing.T) {
	f := newPrivateFixture(t, domain.ShareRead)
	r := &app.PrivateReconciler{Sharing: f.s, Telegram: f.tg, Agent: f.s.Agent, Now: f.s.Now}
	menus := &countingMenus{}
	d := app.NewPrivateDashboard(f.p, r, "bot", menus)
	for i := 0; i < 3; i++ {
		if err := d.Refresh(context.Background(), 10, true); err != nil {
			t.Fatal(err)
		}
	}
	if menus.calls != 1 {
		t.Fatalf("setMyCommands calls = %d", menus.calls)
	}
}

func TestSharingGrantee(t *testing.T) {
	f := newPrivateFixture(t, domain.ShareRead)
	if !f.s.Grantee(10) || f.s.Grantee(11) {
		t.Fatal("grantee lookup wrong")
	}
	if err := f.s.ChangeState(context.Background(), f.g.ID, f.g.Revision, domain.GrantRevoked, f.now); err != nil {
		t.Fatal(err)
	}
	if f.s.Grantee(10) {
		t.Fatal("revoked grant still trusted")
	}
}
