package ds

import (
	"iter"
	"maps"
	"slices"
)

// OrderedMap implements a map with ordered keys.
// It iterates in insertion order.
type OrderedMap[K comparable, V any] struct {
	data  map[K]V
	order []K
}

// MakeOrderedMap creates a new ordered map value
func MakeOrderedMap[K comparable, V any]() OrderedMap[K, V] {
	return OrderedMap[K, V]{
		data: make(map[K]V),
	}
}

// NewOrderedMap instantiates a new ordered map
func NewOrderedMap[K comparable, V any]() *OrderedMap[K, V] {
	return &OrderedMap[K, V]{
		data: make(map[K]V),
	}
}

func MakeOrderedMapWithCap[K comparable, V any](cap int) OrderedMap[K, V] {
	return OrderedMap[K, V]{
		data:  make(map[K]V, cap),
		order: make([]K, 0, cap),
	}
}

// MakeOrderedMapWithPairs instantiates a new ordered map with the given pairs
func MakeOrderedMapWithPairs[K comparable, V any](pairs ...Pair[K, V]) OrderedMap[K, V] {
	m := MakeOrderedMapWithCap[K, V](len(pairs))

	for _, pair := range pairs {
		m.Set(pair.Key, pair.Value)
	}

	return m
}

// NewOrderedMapWithCap instantiates a new ordered map with the given capacity
func NewOrderedMapWithCap[K comparable, V any](cap int) *OrderedMap[K, V] {
	return &OrderedMap[K, V]{
		data:  make(map[K]V, cap),
		order: make([]K, 0, cap),
	}
}

// NewOrderedMapWithPairs instantiates a new ordered map with the given pairs
func NewOrderedMapWithPairs[K comparable, V any](pairs ...Pair[K, V]) *OrderedMap[K, V] {
	m := NewOrderedMapWithCap[K, V](len(pairs))

	for _, pair := range pairs {
		m.Set(pair.Key, pair.Value)
	}

	return m
}

func (m *OrderedMap[K, V]) Len() int {
	return len(m.data)
}

func (m *OrderedMap[K, V]) Copy() *OrderedMap[K, V] {
	return &OrderedMap[K, V]{
		data:  maps.Clone(m.data),
		order: slices.Clone(m.order),
	}
}

func (m OrderedMap[K, V]) CopyVal() OrderedMap[K, V] {
	return OrderedMap[K, V]{
		data:  maps.Clone(m.data),
		order: slices.Clone(m.order),
	}
}

// Get return the value for the given key
func (m *OrderedMap[K, V]) Get(key K) V {
	return m.data[key]
}

// GetOK returns the value for the given key an a bool
// flag that is false when the key is not present
func (m *OrderedMap[K, V]) GetOk(key K) (V, bool) {
	val, ok := m.data[key]
	return val, ok
}

// Set adds a new key value pair or sets an existing
// key to the given value
func (m *OrderedMap[K, V]) Set(key K, val V) *OrderedMap[K, V] {
	_, present := m.data[key]
	m.data[key] = val
	if !present {
		m.order = append(m.order, key)
	}

	return m
}

// Includes checks if the given key exists within the map
func (m *OrderedMap[K, V]) Includes(key K) bool {
	_, present := m.data[key]
	return present
}

// Insert adds a new pair if the key is not already present in the map
// otherwise it does nothing and returns false
func (m *OrderedMap[K, V]) Insert(key K, val V) bool {
	_, present := m.data[key]
	if present {
		return false
	}

	m.Set(key, val)
	return true
}

// Insert adds a new pair if the key is not already present in the map and returns the newly added value
// otherwise it does nothing and returns the already existing value
func (m *OrderedMap[K, V]) InsertGet(key K, val V) V {
	existingVal, present := m.data[key]
	if present {
		return existingVal
	}

	m.Set(key, val)
	return val
}

// Delete removes the given key and returns true when the key was
// found
func (m *OrderedMap[K, V]) Delete(key K) bool {
	_, present := m.data[key]
	if !present {
		return false
	}

	delete(m.data, key)
	m.removeFromOrder(key)
	return true
}

func (m *OrderedMap[K, V]) removeFromOrder(key K) {
	for i, k := range m.order {
		if k == key {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return
		}
	}
}

// All returns an iterator that iterates over all
// key value pairs in insertion order
func (m *OrderedMap[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for _, key := range m.order {
			if !yield(key, m.data[key]) {
				return
			}
		}
	}
}

// All returns an iterator that iterates over all
// keys in insertion order
func (m *OrderedMap[K, V]) Keys() iter.Seq[K] {
	return func(yield func(K) bool) {
		for _, key := range m.order {
			if !yield(key) {
				return
			}
		}
	}
}

// All returns an iterator that iterates over all
// values in insertion order
func (m *OrderedMap[K, V]) Values() iter.Seq[V] {
	return func(yield func(V) bool) {
		for _, key := range m.order {
			if !yield(m.data[key]) {
				return
			}
		}
	}
}
