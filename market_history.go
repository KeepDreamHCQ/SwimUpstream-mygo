package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"swimupstream/internal/localfile"
)

const searchHistoryLimit = 20

type searchHistory struct {
	queries []string
	path    string
	lock    *os.File
	err     error
}

func (a *app) openSearchHistory() {
	dir, err := localfile.ConfigDir()
	if err == nil {
		err = a.market.history.load(filepath.Join(dir, "search-history.json"))
	}
	if err != nil {
		a.market.history.err = fmt.Errorf("无法读取搜索记录 · %w", err)
	}
}

func (h *searchHistory) load(path string) error {
	lock, err := localfile.Lock(path)
	if err != nil {
		if errors.Is(err, localfile.ErrLocked) {
			return errors.New("另一个 SwimUpstream 实例正在使用搜索记录")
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
