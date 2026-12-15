package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

func (h *botHub) tryRustTurn(ctx context.Context, threadID, input string) bool {
	if h.rustChat == nil {
		return false
	}
	h.store.mu.Lock()
	thread := h.store.threads[threadID]
	if thread == nil {
		h.store.mu.Unlock()
		return false
	}
	bot := h.store.botLocked(thread.BotID)
	if bot == nil {
		h.store.mu.Unlock()
		return false
	}
	model := bot.Settings.Model
	if thread.ACPModelOption != "" {
		model = thread.ACPModelOption
	}
	system := fmt.Sprintf("You are %s, a Vectra chat agent. You handle conversation and cannot run tools in this mode. If work requires Supercharge, ask the user to send /work followed by the task.", bot.Name)
	if bot.Title != "" {
		system += "\nRole: " + bot.Title
	}
	if bot.Description != "" {
		system += "\nDescription: " + bot.Description
	}
	if bot.Instructions != "" {
		system += "\nOwner instructions:\n" + bot.Instructions
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	h.rustCancels[threadID] = cancel
	h.store.mu.Unlock()
	defer cancel()

	text, err := h.completeRustTurn(ctx, rustChatInput{Agent: threadID, Thread: threadID, Message: input, Model: model}, system)
	h.store.mu.Lock()
	delete(h.rustCancels, threadID)
	stopped := errors.Is(ctx.Err(), context.Canceled)
	if err == nil && !stopped && h.store.threads[threadID] != nil {
		h.appendLocked(threadID, &message{Role: "bot", Kind: "text", Text: text})
	}
	h.store.mu.Unlock()
	if stopped {
		h.finishTurn(threadID, nil, "cancelled", nil)
	} else {
		h.finishTurn(threadID, nil, "", err)
	}
	return true
}

func (h *botHub) completeRustTurn(ctx context.Context, input rustChatInput, system string) (string, error) {
	if len(input.Message) > rustChatMaxMessage {
		return "", errors.New("message is too long for Vectra chat")
	}
	release, ok := h.rustChat.reserve(input)
	if !ok {
		return "", errors.New("Vectra chat is busy; try again")
	}
	defer release()
	var overlay []string
	for _, file := range providerEnvFiles() {
		overlay = append(overlay, readEnvFile(file)...)
	}
	if _, err := applyProvider(envMap(overlay)); err != nil {
		return "", errors.New("could not apply the saved provider settings")
	}
	if _, err := h.rustChat.rpc(ctx, "profile.set", map[string]string{"agent": input.Agent, "system": system}, overlay); err != nil {
		return "", errors.New("could not configure the Vectra chat profile")
	}
	text, err := h.rustChat.rpc(ctx, "chat.send", input, overlay)
	if err != nil {
		return "", errors.New("Vectra chat did not return a reply; check the selected provider and installed Supercharge build")
	}
	return text, nil
}
