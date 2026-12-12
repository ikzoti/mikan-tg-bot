package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
)

type access struct {
	panelURL, panelToken string
	botURL, botToken     string
}

type hostState struct {
	Adapters map[string]struct {
		PanelToken string `json:"panel_token"`
		Status     string `json:"status"`
	} `json:"adapters"`
	PanelAPI string `json:"panel_api"`
}

func accessOfState(path, id string) (access, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return access{}, err
	}
	var st hostState
	if err := json.Unmarshal(b, &st); err != nil {
		return access{}, fmt.Errorf("%s: %w", path, err)
	}
	a, ok := st.Adapters[id]
	switch {
	case !ok:
		return access{}, fmt.Errorf("addon %q is not installed in %s", id, path)
	case a.Status != "running":
		return access{}, fmt.Errorf("addon %q is %q, not running", id, a.Status)
	case a.PanelToken == "":
		return access{}, fmt.Errorf("addon %q has no panel token", id)
	case st.PanelAPI == "":
		return access{}, errors.New("host state has no panel_api address")
	}
	base := "http://" + st.PanelAPI
	return access{panelURL: base + "/panel/v2", panelToken: a.PanelToken, botURL: base, botToken: "0:" + a.PanelToken}, nil
}

func accessOfEnv() (access, error) {
	a := access{
		panelURL:   os.Getenv("MIKAN_PANEL_URL"),
		panelToken: os.Getenv("MIKAN_PANEL_TOKEN"),
		botURL:     os.Getenv("MIKAN_BOT_API_URL"),
		botToken:   os.Getenv("MIKAN_BOT_TOKEN"),
	}
	for k, v := range map[string]string{
		"MIKAN_PANEL_URL":   a.panelURL,
		"MIKAN_PANEL_TOKEN": a.panelToken,
		"MIKAN_BOT_API_URL": a.botURL,
		"MIKAN_BOT_TOKEN":   a.botToken,
	} {
		if v == "" {
			return access{}, fmt.Errorf("%s is not set", k)
		}
	}
	return a, nil
}

func watchState(ctx context.Context, path, id string, every time.Duration, log *slog.Logger, run func(context.Context, access)) {
	var (
		cur    access
		cancel context.CancelFunc = func() {}
		done   chan struct{}
		told   string
	)
	stop := func() {
		cancel()
		if done != nil {
			<-done
			done = nil
		}
	}
	defer stop()
	timer := time.NewTimer(every)
	defer timer.Stop()
	for {
		a, err := accessOfState(path, id)
		if err != nil {
			if err.Error() != told {
				told = err.Error()
				log.Warn("waiting for addon access", "err", err)
			}
			stop()
			cur = access{}
		} else {
			told = ""
		}
		if err == nil && a != cur {
			if done != nil {
				log.Info("addon access changed: restarting")
			}
			stop()
			cur = a
			rctx, c := context.WithCancel(ctx)
			cancel = c
			done = make(chan struct{})
			go func(d chan struct{}) { defer close(d); run(rctx, a) }(done)
		}
		timer.Reset(every)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
