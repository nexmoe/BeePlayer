package plugin

import (
	"testing"
	"time"
)

func TestDevToolSubscription(t *testing.T) {
	t.Run("user sees plugin log entries and can unsubscribe", func(t *testing.T) {
		// Given a plugin instance and a devtool subscriber.
		i, err := NewInstance(InstanceOptions{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		defer i.Close()
		received := make(chan LogEntry, 2)
		unsubscribe := i.SubscribeLogs(func(e LogEntry) { received <- e })
		// When the plugin writes a log entry.
		if _, err = i.Eval(`beeplayer.console.warn('attention')`); err != nil {
			t.Fatal(err)
		}
		// Then the devtool receives it and can stop listening.
		select {
		case e := <-received:
			if e.Level != "warn" || e.Message != "attention" {
				t.Fatalf("entry %#v", e)
			}
		case <-time.After(time.Second):
			t.Fatal("missing log")
		}
		unsubscribe()
		if _, err = i.Eval(`console.log('later')`); err != nil {
			t.Fatal(err)
		}
		select {
		case e := <-received:
			t.Fatalf("unexpected entry %#v", e)
		default:
		}
		logs := i.Logs()
		if len(logs) != 2 || logs[1].Message != "later" {
			t.Fatalf("log history %#v", logs)
		}
	})
}
