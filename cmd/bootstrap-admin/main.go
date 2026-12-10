package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/d-2000/confighunter/internal/auth"
	"github.com/d-2000/confighunter/internal/config"
	"github.com/d-2000/confighunter/internal/pipeline"
	"github.com/d-2000/confighunter/internal/storage"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap-admin:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	keyID := strings.TrimSpace(os.Getenv("CONFIG_ENCRYPTION_ACTIVE_KEY_ID"))
	keyringPath := strings.TrimSpace(os.Getenv("CONFIG_ENCRYPTION_KEYS_FILE"))
	if keyID == "" || keyringPath == "" {
		return errors.New("CONFIG_ENCRYPTION_ACTIVE_KEY_ID and CONFIG_ENCRYPTION_KEYS_FILE are required")
	}
	envelope, err := pipeline.LoadKeyringFile(keyID, keyringPath)
	if err != nil {
		return fmt.Errorf("load encryption keyring: %w", err)
	}
	dbOpenCtx, cancelDBOpen := context.WithTimeout(context.Background(), time.Minute)
	db, err := storage.Open(dbOpenCtx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns, cfg.DatabaseConnectTTL)
	cancelDBOpen()
	if err != nil {
		return err
	}
	defer db.Close()
	service, err := auth.NewService(db, envelope, "ConfigHunter")
	if err != nil {
		return err
	}

	reader := bufio.NewReader(os.Stdin)
	fmt.Print("Administrator username: ")
	username, err := reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("read username: %w", err)
	}
	username = strings.TrimSpace(username)
	password, err := readPassword(reader, "Administrator password: ")
	if err != nil {
		return err
	}
	confirm, err := readPassword(reader, "Repeat password: ")
	if err != nil {
		return err
	}
	if password != confirm {
		return errors.New("passwords do not match")
	}
	bootstrapCtx, cancelBootstrap := context.WithTimeout(context.Background(), time.Minute)
	defer cancelBootstrap()
	result, err := service.Bootstrap(bootstrapCtx, username, password)
	if err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("Administrator created. This setup token is displayed only once.")
	fmt.Println("Username:", result.Username)
	fmt.Println("Bootstrap token:", result.BootstrapToken)
	fmt.Println("Bootstrap token expires at (UTC):", result.ExpiresAt.Format(time.RFC3339))
	fmt.Println("TOTP provisioning URI:")
	fmt.Println(result.ProvisioningURI)
	provisioning, err := url.Parse(result.ProvisioningURI)
	if err != nil {
		return fmt.Errorf("parse TOTP provisioning URI: %w", err)
	}
	fmt.Println("TOTP secret for manual authenticator entry:", provisioning.Query().Get("secret"))
	fmt.Println()
	fmt.Println("Import the URI into your authenticator app, then confirm setup using POST /auth/setup/confirm.")
	fmt.Println("The bootstrap token and TOTP code are both required. Do not share this terminal output.")
	return nil
}

func readPassword(reader *bufio.Reader, prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !isatty(fd) {
		return "", errors.New("password input requires an interactive terminal")
	}
	var old syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&old)))
	if errno != 0 {
		return "", fmt.Errorf("disable terminal echo: %w", errno)
	}
	hidden := old
	hidden.Lflag &^= syscall.ECHO
	_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&hidden)))
	if errno != 0 {
		return "", fmt.Errorf("disable terminal echo: %w", errno)
	}
	fmt.Print(prompt)
	line, readErr := reader.ReadString('\n')
	_, _, restoreErr := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&old)))
	fmt.Println()
	if restoreErr != 0 {
		return "", fmt.Errorf("restore terminal settings: %w", restoreErr)
	}
	if readErr != nil {
		return "", fmt.Errorf("read password: %w", readErr)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func isatty(fd int) bool {
	var term syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&term)))
	return errno == 0
}
