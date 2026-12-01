package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type sailCLICommand struct{ Action, URL, Name, Folder, QueueID, Mode string }
type sailCLIReply struct{ ID, Status, Error, Language string }

func parseSailCLI(args []string) (sailCLICommand, error) {
	c := sailCLICommand{QueueID: "main", Mode: "review"}
	if len(args) < 1 {
		return c, errors.New("Choose add or start-queue")
	}
	c.Action = args[0]
	flags := flag.NewFlagSet("Sail", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&c.URL, "url", "", "")
	flags.StringVar(&c.Name, "name", "", "")
	flags.StringVar(&c.Folder, "folder", "", "")
	flags.StringVar(&c.QueueID, "queue", "main", "")
	flags.StringVar(&c.Mode, "mode", "review", "")
	if e := flags.Parse(args[1:]); e != nil || flags.NArg() != 0 {
		return c, errors.New("Invalid Sail command options")
	}
	if c.QueueID == "" || len(c.QueueID) > 80 {
		return c, errors.New("Invalid queue ID")
	}
	if c.Action == "start-queue" {
		if c.URL != "" || c.Name != "" || c.Folder != "" || c.Mode != "review" {
			return c, errors.New("Queue start accepts only a queue ID")
		}
		return c, nil
	}
	if c.Action != "add" {
		return c, errors.New("Choose add or start-queue")
	}
	if validateURL(c.URL) != nil || len(c.URL) > 16384 {
		return c, errors.New("Use a direct HTTP(S) URL without credentials")
	}
	if c.Mode != "review" && c.Mode != "queue" && c.Mode != "start-queue" {
		return c, errors.New("Choose review, queue or start-queue mode")
	}
	if len(c.Name) > 1024 || len(c.Folder) > 4096 {
		return c, errors.New("Sail command value is too long")
	}
	return c, nil
}
func validateSailEndpoint(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || u.Opaque != "" {
		return nil, errors.New("Invalid local Sail endpoint")
	}
	port, e := strconv.Atoi(u.Port())
	if e != nil || port < 1 || port > 65535 || u.Host != net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) {
		return nil, errors.New("Invalid local Sail endpoint")
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 3 || parts[0] != "" || parts[2] != "" || len(parts[1]) != 48 {
		return nil, errors.New("Invalid local Sail endpoint")
	}
	for _, c := range parts[1] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return nil, errors.New("Invalid local Sail endpoint")
		}
	}
	return u, nil
}
func sendSailCLI(ctx context.Context, endpoint string, c sailCLICommand) (sailCLIReply, error) {
	var reply sailCLIReply
	u, e := validateSailEndpoint(endpoint)
	if e != nil {
		return reply, e
	}
	u.Path += "cli-control"
	body, _ := json.Marshal(c)
	request, e := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(body))
	if e != nil {
		return reply, errors.New("Could not prepare the local command")
	}
	request.Header.Set("X-Sail", "1")
	request.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, ResponseHeaderTimeout: 10 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, e := client.Do(request)
	if e != nil {
		return reply, errors.New("Sail command outcome is unknown; check the existing app before trying again")
	}
	defer response.Body.Close()
	data, e := io.ReadAll(io.LimitReader(response.Body, 16385))
	if e != nil || len(data) > 16384 || json.Unmarshal(data, &reply) != nil {
		return sailCLIReply{}, errors.New("Sail returned an unreadable command result; check the existing app")
	}
	if response.StatusCode != 200 || reply.Error != "" {
		return reply, errors.New("Sail refused the command; check the existing app and any pending entry")
	}
	if (reply.Status != "Queue started" && reply.Status != "Awaiting review" && reply.Status != "Download accepted") || (reply.Status != "Queue started" && !validCLIJobID(reply.ID)) {
		return reply, errors.New("Sail returned an unreadable command result; check the existing app")
	}
	return reply, nil
}
func sailCLIText(code, key string) string {
	if !validLanguage(code) {
		code = "en"
	}
	data, e := localeFiles.ReadFile("locales/" + code + ".json")
	if e != nil {
		return key
	}
	var catalog map[string]string
	if json.Unmarshal(data, &catalog) != nil || catalog[key] == "" {
		return key
	}
	return catalog[key]
}
func runSailCLI(args []string, out, errOut io.Writer) int {
	code := "en"
	if value := os.Getenv("SAIL_CLI_LANGUAGE"); validLanguage(value) {
		code = value
	}
	say := func(key string) string { return sailCLIText(code, key) }
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help") {
		fmt.Fprintln(out, say("Sail command line requires an already running app. Set SAIL_ENDPOINT to its private local address. Keep that address private. URLs in command arguments may be visible to other local processes. No automatic retries after an uncertain result."))
		fmt.Fprintln(out, "--sail-control add --url URL [--name NAME] [--folder PATH] [--queue ID] [--mode review|queue|start-queue]")
		fmt.Fprintln(out, "--sail-control start-queue [--queue ID]")
		fmt.Fprintln(out, say("Review is the default and starts no download. A refused command may leave a pending review entry. No automatic app launch, shutdown or network disconnect."))
		fmt.Fprintln(out, say("Queue mode holds only the new entry and preserves queue running state. Start-queue mode starts the selected queue and can launch its other files. Inspect pending entries before retrying an uncertain command. URL arguments may remain in shell history; SAIL_ENDPOINT is inherited by child processes."))
		fmt.Fprintln(out, "SAIL_CLI_LANGUAGE: ar en zh-CN es fr pt hi ru la es-419 de")
		return 0
	}
	c, e := parseSailCLI(args)
	if e != nil {
		fmt.Fprintln(errOut, say(e.Error()))
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	reply, e := sendSailCLI(ctx, os.Getenv("SAIL_ENDPOINT"), c)
	if e != nil {
		fmt.Fprintln(errOut, say(e.Error()))
		if validCLIJobID(reply.ID) {
			fmt.Fprintln(errOut, say("Pending entry"), reply.ID)
		}
		return 3
	}
	fmt.Fprintln(out, say(reply.Status), reply.ID)
	return 0
}
func validCLIJobID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
