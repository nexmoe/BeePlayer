package render

import "testing"

func TestUserKeepsPublishedFramesWhileProducerRuns(t *testing.T) {
	t.Run("user keeps the last picture while newer frames replace each other", func(t *testing.T) {
		// Given a consumer displaying a frame and a three-slot producer.
		s := &asyncSurface{}
		slot := frameMailbox(s.mailbox.Load()).next()
		s.frames[slot].generation = 1
		s.publish(slot)
		held := s.takeFrame()
		// When the producer advances independently for several frames.
		for gen := uint64(2); gen != 12; gen++ {
			before := frameMailbox(s.mailbox.Load())
			free := before.next()
			if free == before.taken() || free == before.latest() || free < 0 || free >= frameSlots {
				t.Fatalf("producer writing a reserved slot %d (mailbox %04b)", free, before)
			}
			s.frames[free].generation = gen
			s.publish(free)
		}
		// Then the buffer backing the last returned frame survives and the next
		// consumer acquisition takes the most recently published frame.
		if got := s.frames[slot].generation; got != held.generation {
			t.Fatalf("consumer's existing slot changed from %d to %d", held.generation, got)
		}
		if got := s.takeFrame().generation; got != 11 {
			t.Fatalf("next frame generation = %d, want 11", got)
		}
	})
}

func TestUserRenderWakeAfterEmptyUpdate(t *testing.T) {
	t.Run("user gets a callback arriving after an empty render update", func(t *testing.T) {
		// Given several callbacks for one available update.
		pending := make(chan struct{}, 1)
		signalFrame(pending)
		signalFrame(pending)
		<-pending
		// When another callback arrives after the empty update was consumed.
		signalFrame(pending)
		// Then the renderer gets one more chance to update.
		select {
		case <-pending:
		default:
			t.Fatal("late wake was lost")
		}
		select {
		case <-pending:
			t.Fatal("coalesced callbacks left an unnecessary wake")
		default:
		}
	})
}

func TestUserReceivesTheNewestOfFourFrames(t *testing.T) {
	t.Run("user sees the fourth picture after a busy renderer advances", func(t *testing.T) {
		// Given four successive published pictures, including the fourth slot.
		s := &asyncSurface{}
		if len(s.frames) < 4 {
			t.Fatalf("renderer has %d slots, want 4", len(s.frames))
		}
		for slot := 0; slot < 4; slot++ {
			s.frames[slot].generation = uint64(slot + 1)
			s.publish(slot)
		}
		// When the consumer takes the latest picture.
		got := s.takeFrame()
		// Then the most recent generation is presented.
		if got.generation != 4 {
			t.Fatalf("got generation %d, want 4", got.generation)
		}
	})
}
