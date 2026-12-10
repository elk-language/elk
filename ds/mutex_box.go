package ds

import "sync"

// A box that wraps a value with a mutex.
type MutexBox[V any] struct {
	value V
	mu    sync.Mutex
}

func NewMutexBox[V any](val V) *MutexBox[V] {
	return &MutexBox[V]{
		value: val,
	}
}

func MakeMutexBox[V any](val V) MutexBox[V] {
	return MutexBox[V]{
		value: val,
	}
}

func (b *MutexBox[V]) Lock() {
	b.mu.Lock()
}

func (b *MutexBox[V]) Unlock() {
	b.mu.Unlock()
}

func (b *MutexBox[V]) Get() V {
	b.Lock()
	defer b.Unlock()

	return b.value
}

func (b *MutexBox[V]) GetUnsafe() V {
	return b.value
}

func (b *MutexBox[V]) Set(val V) {
	b.Lock()
	defer b.Unlock()

	b.value = val
}

func (b *MutexBox[V]) SetUnsafe(val V) {
	b.value = val
}
