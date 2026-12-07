package runtime

import "testing"

func TestBroker(t *testing.T) {
	b := NewBroker()
	a, cancelA, _ := b.Subscribe(1)
	other, cancelO, _ := b.Subscribe(2)
	b.Emit(1, 7)
	if v := <-a; v != 7 {
		t.Errorf("got %d", v)
	}
	select {
	case v := <-other:
		t.Errorf("page 2 got event %d for page 1", v)
	default:
	}
	cancelA()
	cancelO()
	if b.Streams() != 0 {
		t.Errorf("streams after cancel = %d", b.Streams())
	}
	cancelA() // double cancel is harmless
	if b.Streams() != 0 {
		t.Errorf("streams after double cancel = %d", b.Streams())
	}

	var cancels []func()
	for i := 0; i < MaxStreams; i++ {
		_, c, ok := b.Subscribe(3)
		if !ok {
			t.Fatalf("stream %d refused", i)
		}
		cancels = append(cancels, c)
	}
	if _, _, ok := b.Subscribe(3); ok {
		t.Error("stream above the cap accepted")
	}
	cancels[0]()
	if _, c, ok := b.Subscribe(3); !ok {
		t.Error("slot not freed")
	} else {
		c()
	}
	var nilBroker *Broker
	nilBroker.Emit(1, 1) // must not panic
}
