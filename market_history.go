package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"adata/internal/localfile"
)

const searchHistoryLimit = 20

type searchHistory struct {
	queries []string
	path    string
	lock    *os.File
	err     error
}

func (a *app) openSearchHistory() {
	dir, err := os.UserConfigDir()
	if err == nil {
		err = a.market.history.load(filepath.Join(dir, "aData", "search-history.json"))
	}
	if err != nil {
		a.market.history.err = fmt.Errorf("无法读取搜索记录 · %w", err)
	}
}

func (h *searchHistory) load(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return errors.New("另一个 aData 实例正在使用搜索记录")
		}
		return err
	}
	var queries []string
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &queries)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		lock.Close()
		return err
	}
	for _, query := range slices.Backward(queries) {
		h.remember(query)
	}
	h.path, h.lock = path, lock
	return nil
}

func (h *searchHistory) close() {
	if h.lock != nil {
		h.lock.Close()
		h.lock = nil
	}
}

func (h *searchHistory) remember(query string) {
	query = strings.TrimSpace(query)
	if query == "" || h.err == nil && len(h.queries) > 0 && h.queries[0] == query {
		return
	}
	h.queries = slices.DeleteFunc(h.queries, func(q string) bool { return strings.EqualFold(q, query) })
	h.queries = slices.Insert(h.queries, 0, query)
	h.queries = slices.Delete(h.queries, min(searchHistoryLimit, len(h.queries)), len(h.queries))
	if h.lock == nil {
		return
	}
	data, err := json.Marshal(h.queries)
	if err == nil {
		err = localfile.Write(h.path, append(data, '\n'))
	}
	if err != nil {
		err = fmt.Errorf("无法保存搜索记录 · %w", err)
	}
	h.err = err
}
