//go:build !windows

package main

type taskbarStatusStrip struct{}

func newTaskbarStatusStrip(_, _ func()) *taskbarStatusStrip {
	return nil
}

func (*taskbarStatusStrip) update(statusBarRender, string) {}

func (*taskbarStatusStrip) close() {}
