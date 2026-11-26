//go:build !darwin

package main

import (
	"context"

	"github.com/egoist/mygo"
)

type fallbackAlertNotifier struct {
	onAck func(string)
}

func newSystemAlertNotifier(onAck func(string), _ func()) alertNotifier {
	return &fallbackAlertNotifier{onAck: onAck}
}

func (n *fallbackAlertNotifier) Show(ctx context.Context, ident, title, body string) error {
	note := mygo.NewNotification(mygo.NotificationOptions{
		ID:    ident,
		Title: title,
		Body:  body,
	})
	if n.onAck != nil {
		note.OnClick(func() { n.onAck(ident) })
	}
	return note.ShowContext(ctx)
}

func (n *fallbackAlertNotifier) Close(ident string) {
	mygo.NewNotification(mygo.NotificationOptions{ID: ident}).Close()
}
