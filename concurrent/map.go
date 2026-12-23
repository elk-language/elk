package concurrent

import (
	"iter"
	"sync"
)

type Map[K comparable, V any] struct {
	Map map[K]V
	mu  sync.RWMutex
}

func MakeMap[K comparable, V any]() Map[K, V] {
	return Map[K, V]{
		Map: make(map[K]V),
	}
}

func NewMap[K comparable, V any]() *Map[K, V] {
	return &Map[K, V]{
		Map: make(map[K]V),
	}
}

func NewMapWithValues[K comparable, V any](m map[K]V) *Map[K, V] {
	return &Map[K, V]{
		Map: m,
	}
}

func (m *Map[K, V]) Clear() {
	m.Lock()
	m.ClearUnsafe()
	m.Unlock()
}

func (m *Map[K, V]) ClearUnsafe() {
	m.Map = make(map[K]V)
}

func (m *Map[K, V]) Lock() {
	m.mu.Lock()
}

func (m *Map[K, V]) Unlock() {
	m.mu.Unlock()
}

func (m *Map[K, V]) Len() int {
	return len(m.Map)
}

func (m *Map[K, V]) Get(key K) (val V, ok bool) {
	m.mu.RLock()
	val, ok = m.Map[key]
	m.mu.RUnlock()
	return val, ok
}

func (m *Map[K, V]) GetUnsafe(key K) (val V, ok bool) {
	val, ok = m.Map[key]
	return val, ok
}

func (m *Map[K, V]) Delete(key K) bool {
	m.Lock()
	defer m.Unlock()
	return m.DeleteUnsafe(key)
}

func (m *Map[K, V]) DeleteUnsafe(key K) bool {
	if m.ContainsUnsafe(key) {
		delete(m.Map, key)
		return true
	}

	return false
}

func (m *Map[K, V]) Set(key K, value V) {
	m.mu.Lock()
	m.Map[key] = value
	m.mu.Unlock()
}

func (m *Map[K, V]) SetUnsafe(key K, value V) {
	m.Map[key] = value
}

func (m *Map[K, V]) Contains(key K) bool {
	m.Lock()
	defer m.Unlock()
	return m.ContainsUnsafe(key)
}

func (m *Map[K, V]) ContainsUnsafe(key K) bool {
	_, ok := m.GetUnsafe(key)
	return ok
}

// All returns an iterator that iterates over all
// key value pairs
func (m *Map[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		m.Lock()
		defer m.Unlock()

		for key, val := range m.Map {
			if !yield(key, val) {
				return
			}
		}
	}
}

// All returns an iterator that iterates over all
// keys
func (m *Map[K, V]) Keys() iter.Seq[K] {
	return func(yield func(K) bool) {
		m.Lock()
		defer m.Unlock()

		for key := range m.Map {
			if !yield(key) {
				return
			}
		}
	}
}

// All returns an iterator that iterates over all
// values
func (m *Map[K, V]) Values() iter.Seq[V] {
	return func(yield func(V) bool) {
		m.Lock()
		defer m.Unlock()

		for _, val := range m.Map {
			if !yield(val) {
				return
			}
		}
	}
}
