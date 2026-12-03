package domain

import (
	"errors"
	"fmt"
)

// Sentinel errors shared by the application layer and the adapters. Adapters
// translate their transport-specific failures into these so the application
// can branch with errors.Is without importing any library.
var (
	// ErrNotConfigured means the plugin has no usable configuration yet.
	ErrNotConfigured = errors.New("plugin is not configured")
	// ErrAgentGone means Herdr no longer knows the targeted agent or pane.
	ErrAgentGone = errors.New("agent is gone")
	// ErrAgentBusy means Herdr cannot read alternate-screen history while
	// the targeted agent is working.
	ErrAgentBusy = errors.New("agent is busy")
	// ErrAgentBlocked means Herdr refused a prompt because the agent waits
	// at a question or approval dialog (Herdr 0.9.3 and later). The refusal
	// comes before any input reaches the pane, so typing the text instead
	// never doubles it.
	ErrAgentBlocked = errors.New("agent is waiting at a dialog")
	// ErrPromptNotSubmitted means a prompt typed into the pane of an agent
	// Herdr does not drive still sits in its input box after the enter: the
	// agent took the text but not the submission, so the message waits
	// there until someone presses enter in the pane.
	ErrPromptNotSubmitted = errors.New("prompt typed but not submitted")
	// ErrTopicGone means the Telegram topic was deleted.
	ErrTopicGone = errors.New("topic is gone")
	// ErrTopicClosed means the Telegram topic is closed and rejects writes.
	ErrTopicClosed = errors.New("topic is closed")
	// ErrTopicMuted means an operator closed the topic by hand, so the
	// mirror skips it; the reconciler uses it to short-circuit and never
	// returns it to the daemon.
	ErrTopicMuted = errors.New("topic is muted")
	// ErrForbidden means the bot was removed from the chat or lost rights,
	// or a private chat is closed to it (the user never pressed Start or
	// blocked the bot).
	ErrForbidden = errors.New("bot is forbidden in chat")
	// ErrRecipientUnavailable means one private recipient closed the chat
	// to the bot (blocked it or never pressed Start). Unlike ErrForbidden it
	// concerns a single contact and is never fatal for the daemon.
	ErrRecipientUnavailable = errors.New("private recipient is unavailable")
	// ErrMessageGone means the bot message to edit or delete no longer
	// exists; the dashboard recreates its message on it.
	ErrMessageGone = errors.New("message is gone")
	// ErrBotUnauthorized means the bot token is invalid or revoked.
	ErrBotUnauthorized = errors.New("bot token is unauthorized")
	// ErrPollerConflict means another process is polling the same bot.
	ErrPollerConflict = errors.New("another poller owns this bot")
	// ErrChatMigrated means the chat id changed; see ChatMigratedError.
	ErrChatMigrated = errors.New("chat migrated to a new id")
	// ErrTransient wraps a Telegram failure the adapter treats as passing
	// (a network error, 429 or 5xx) once its own retries are spent; the
	// original error stays in the chain. A later attempt may succeed, so a
	// caller may schedule one; every other failure is final for the call.
	ErrTransient = errors.New("transient telegram failure")
	// ErrDisconnected means the Herdr socket connection was lost.
	ErrDisconnected = errors.New("disconnected from herdr")
	// ErrAlreadyRunning means another daemon holds the pid file.
	ErrAlreadyRunning = errors.New("daemon is already running")
	// ErrNotRunning means no daemon is running.
	ErrNotRunning = errors.New("daemon is not running")
	// ErrUnsupportedPlatform means the operation has no implementation on
	// this OS.
	ErrUnsupportedPlatform = errors.New("not supported on this platform")
	// ErrControlUnavailable means the daemon is not listening on its
	// control channel: it is not running, or it is an older build that
	// only understands signals.
	ErrControlUnavailable = errors.New("daemon control channel unavailable")
	// ErrUnknownOption means the option key is not in the registry.
	ErrUnknownOption = errors.New("unknown option")
	// ErrInvalidOption means the value does not fit the option's kind or
	// choice list.
	ErrInvalidOption = errors.New("invalid option value")
	// ErrDuplicateIcon means two statuses would share the same topic icon.
	ErrDuplicateIcon = errors.New("two statuses share an icon")
	// ErrIdleUnsupported means this machine has no source for the input
	// idle time, so presence cannot be measured automatically.
	ErrIdleUnsupported = errors.New("no input idle source on this machine")
	// ErrNoReply means the reply source has no last reply for the agent:
	// unsupported agent kind, unknown working directory, no transcript, or
	// no text after the last prompt. Wrapped with the reason; the caller
	// falls back to the screen.
	ErrNoReply = errors.New("no reply available")
	// ErrUnsupportedAgent means no reader understands the agent kind. It
	// wraps ErrNoReply so the source chain keeps falling through to the
	// screen, and it tells the caller this fallback is expected: an agent
	// nobody can read, not a reader that broke.
	ErrUnsupportedAgent = fmt.Errorf("agent kind not readable: %w", ErrNoReply)
	// ErrStaleTranscript means the read found a reply written before the
	// turn started (another pane in the same directory, a turn with no new
	// transcript): an expected fallback, not a broken reader.
	ErrStaleTranscript = errors.New("stale transcript")
	// ErrReplyPending means the reply source found the agent's session but
	// its newest turn is still running, so whatever text exists is a
	// fragment. It wraps ErrNoReply: a caller that only knows ErrNoReply
	// falls back as before, one that knows this may wait and ask again.
	ErrReplyPending = fmt.Errorf("%w: reply not ready yet", ErrNoReply)
	// ErrFileTooBig means an attachment is larger than the inbox allows or
	// than Telegram lets a bot download.
	ErrFileTooBig = errors.New("file is too big")
	// ErrNotRepository means the agent's working directory is not inside a
	// git repository.
	ErrNotRepository = errors.New("not a git repository")
	// ErrGitMissing means no git binary was found on PATH.
	ErrGitMissing = errors.New("git is not installed")
	// ErrInvalidObserver means an observer id cannot be added or removed:
	// not a positive number, an operator, already an observer, or not an
	// observer on removal. Wrapped with the reason.
	ErrInvalidObserver = errors.New("invalid observer")
	// ErrReleaseUnsigned means a release carries no signed statement
	// (release.txt and release.txt.sig) yet; the updater shows a blocker.
	ErrReleaseUnsigned = errors.New("release is not signed")
	// ErrReleaseSignature means a release's signed statement does not verify
	// against the compiled-in release keys or is malformed.
	ErrReleaseSignature = errors.New("release signature does not verify")
)

// ChatMigratedError carries the replacement chat id when Telegram reports a
// migration. It matches ErrChatMigrated under errors.Is.
type ChatMigratedError struct {
	NewChatID int64
}

func (e *ChatMigratedError) Error() string {
	return fmt.Sprintf("chat migrated to %d", e.NewChatID)
}

// Is makes errors.Is(err, ErrChatMigrated) true for any ChatMigratedError.
func (e *ChatMigratedError) Is(target error) bool {
	return target == ErrChatMigrated
}
