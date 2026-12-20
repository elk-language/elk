package ds

import (
	"iter"
	"slices"
)

// OrderedHashSet implements a set with a custom hashing and equality methods and ordered elements.
// It iterates in insertion order.
type OrderedHashSet[V Hashable] struct {
	data  *HashSet[V]
	order []V
}

// NewOrderedHashSet creates a new ordered hash set value
func NewOrderedHashSet[V Hashable](capacity int) *OrderedHashSet[V] {
	return &OrderedHashSet[V]{
		data: NewHashSet[V](capacity),
	}
}

// NewOrderedHashSetWithValues instantiates a new ordered hash set with the given values
func NewOrderedHashSetWithValues[V Hashable](vals ...V) *OrderedHashSet[V] {
	s := NewOrderedHashSet[V](len(vals))

	for _, val := range vals {
		s.Add(val)
	}

	return s
}

func (s *OrderedHashSet[V]) Len() int {
	return s.data.Len()
}

func (s *OrderedHashSet[V]) Capacity() int {
	return s.data.Capacity()
}

func (s *OrderedHashSet[V]) LeftCapacity() int {
	return s.data.LeftCapacity()
}

func (m *OrderedHashSet[V]) Copy() *OrderedHashSet[V] {
	return &OrderedHashSet[V]{
		data:  m.data.Copy(),
		order: slices.Clone(m.order),
	}
}

// Set adds a new key value pair or sets an existing
// key to the given value
func (s *OrderedHashSet[V]) Add(val V) bool {
	added := s.data.Add(val)
	if added {
		s.order = append(s.order, val)
	}

	return added
}

func (s *OrderedHashSet[V]) Contains(v V) bool {
	return s.data.Contains(v)
}

func (s *OrderedHashSet[V]) Get(v V) (result V, ok bool) {
	return s.data.Get(v)
}

func (s *OrderedHashSet[V]) SetCapacity(capacity int) {
	if s.Capacity() == capacity {
		return
	}

	s.data.SetCapacity(capacity)

	newOrder := make([]V, len(s.order), capacity)
	copy(newOrder, s.order)
	s.order = newOrder
}

// Delete removes the given key and returns true when the key was
// found
func (s *OrderedHashSet[V]) Remove(val V) bool {
	removed := s.data.Remove(val)
	if removed {
		s.removeFromOrder(val)
	}
	return removed
}

func (s *OrderedHashSet[V]) removeFromOrder(val V) {
	for i, v := range s.order {
		if v.EqualAny(val) {
			s.order = append(s.order[:i], s.order[i+1:]...)
			return
		}
	}
}

// All returns an iterator that iterates over all
// values with indices in insertion order
func (s *OrderedHashSet[V]) All() iter.Seq2[int, V] {
	return func(yield func(int, V) bool) {
		for i, val := range s.order {
			if !yield(i, val) {
				return
			}
		}
	}
}

// All returns an iterator that iterates over all
// values in insertion order
func (s *OrderedHashSet[V]) Values() iter.Seq[V] {
	return func(yield func(V) bool) {
		for _, val := range s.order {
			if !yield(val) {
				return
			}
		}
	}
}
