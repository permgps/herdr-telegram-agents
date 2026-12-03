//go:build windows

package system

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// ControlPath is the daemon's control pipe. Windows named pipes live in a
// flat namespace, so the state directory is hashed into the name and two
// plugin installations never collide.
func ControlPath(stateDir string) string {
	sum := sha256.Sum256([]byte(stateDir))
	return `\\.\pipe\herdr-tg-` + hex.EncodeToString(sum[:8])
}

// ListenControl opens the control pipe. Windows releases the name when the
// owning process exits, so there is no stale-socket case to clean up.
//
// The pipe is owned by the current user and only that user and SYSTEM may
// open it. go-winio creates the first instance exclusively, so a pipe of the
// same name that another account created first makes the listen fail; the
// owner check in dialControl keeps clients from talking to such a pipe.
func ListenControl(stateDir string, log *slog.Logger) (net.Listener, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	path := ControlPath(stateDir)
	user, err := currentUserSID()
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	sddl := "O:" + user.String() + "D:P(A;;GA;;;SY)(A;;GA;;;" + user.String() + ")"
	ln, err := winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: sddl})
	if err != nil {
		log.Warn("[FIX] control pipe listen failed; another process may hold the name", slog.String("pipe", path), slog.String("err", err.Error()))
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	return ln, nil
}

// dialControl connects to the daemon's control pipe and refuses a pipe that
// another account owns: someone who created the name before the daemon
// could otherwise answer status requests or swallow stop commands.
func dialControl(ctx context.Context, path string) (net.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	conn, err := winio.DialPipeContext(dialCtx, path)
	if err != nil {
		return nil, err
	}
	if err := checkPipeOwner(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("control pipe %s: %w", path, err)
	}
	return conn, nil
}

// checkPipeOwner fails unless the pipe behind conn is owned by the current
// user.
func checkPipeOwner(conn net.Conn) error {
	f, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return fmt.Errorf("pipe handle unavailable")
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read pipe owner: %w", err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("read pipe owner: %w", err)
	}
	user, err := currentUserSID()
	if err != nil {
		return err
	}
	if owner == nil || !owner.Equals(user) {
		return fmt.Errorf("owned by another account")
	}
	return nil
}

// currentUserSID is the SID of the account this process runs as.
func currentUserSID() (*windows.SID, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("read process user: %w", err)
	}
	return tu.User.Sid, nil
}
