package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"routeweaver/internal/backup"
)

const telegramBackupLimit = 50_000_000

var telegramBackupToken = regexp.MustCompile(`^[0-9]+:[a-zA-Z0-9_-]+$`)

func runBackupTelegram(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("backup-send-telegram", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("archive", "", "encrypted single-file backup")
	chat := fs.Int64("chat-id", 0, "numeric destination chat ID")
	timeout := fs.Duration("timeout", 10*time.Minute, "verification and delivery deadline")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *path == "" || *chat == 0 || *timeout <= 0 || *timeout > 10*time.Minute {
		return errors.New("invalid backup-send-telegram options; supply --archive and --chat-id")
	}
	token := getenv("ROUTEWEAVER_TELEGRAM_BOT_TOKEN")
	if !telegramBackupToken.MatchString(token) {
		return errors.New("supply an existing bot token in ROUTEWEAVER_TELEGRAM_BOT_TOKEN")
	}
	if file, ok := stdin.(*os.File); ok {
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("backup password requires private standard input")
		}
	}
	password, err := readBackupSetPassword(stdin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	receipt, err := sendTelegramBackup(ctx, "https://api.telegram.org/bot"+token+"/sendDocument", *path, password, *chat)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "Telegram backup delivered (message %d).\n", receipt)
	return err
}

func sendTelegramBackup(ctx context.Context, endpoint, path, password string, chat int64) (int64, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > telegramBackupLimit {
		return 0, errors.New("source must be a regular backup file no larger than 50 MB")
	}
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	archive, err := io.ReadAll(io.LimitReader(file, telegramBackupLimit+1))
	if err != nil || len(archive) > telegramBackupLimit {
		return 0, errors.New("backup archive could not be read within the Telegram limit")
	}
	prepared, err := backup.PreviewStream(ctx, bytes.NewReader(archive), password, backup.DefaultLimits())
	if err != nil {
		return 0, fmt.Errorf("backup verification failed: %w", err)
	}
	if err := prepared.Close(); err != nil {
		return 0, err
	}
	var framing bytes.Buffer
	form := multipart.NewWriter(&framing)
	if err := form.WriteField("chat_id", strconv.FormatInt(chat, 10)); err != nil {
		return 0, err
	}
	if _, err := form.CreateFormFile("document", "routeweaver-backup.age"); err != nil {
		return 0, err
	}
	header := framing.Len()
	if err := form.Close(); err != nil {
		return 0, err
	}
	body := io.MultiReader(bytes.NewReader(framing.Bytes()[:header]), bytes.NewReader(archive), bytes.NewReader(framing.Bytes()[header:]))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return 0, errors.New("cannot prepare Telegram backup request")
	}
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.ContentLength = int64(framing.Len() + len(archive))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return 0, errors.New("Telegram delivery result unknown; check the destination before retrying")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("Telegram backup request returned HTTP %d", response.StatusCode)
	}
	var result struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
			Document struct {
				Size int64 `json:"file_size"`
			} `json:"document"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil ||
		!result.OK || result.Result.MessageID <= 0 || result.Result.Chat.ID != chat || result.Result.Document.Size != int64(len(archive)) {
		return 0, errors.New("Telegram did not confirm delivery of the expected backup; check the destination before retrying")
	}
	return result.Result.MessageID, nil
}
