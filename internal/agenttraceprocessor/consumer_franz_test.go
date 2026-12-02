package agenttraceprocessor_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/huangxinxinyu/nano-notebook/internal/agenttraceprocessor"
)

func TestNewFranzConsumerRequiresBoundedGroupConfiguration(t *testing.T) {
	if _, err := agenttraceprocessor.NewFranzConsumer(agenttraceprocessor.FranzConsumerConfig{}); err == nil {
		t.Fatal("empty Kafka consumer configuration was accepted")
	}
	consumer, err := agenttraceprocessor.NewFranzConsumer(agenttraceprocessor.FranzConsumerConfig{
		Brokers: []string{"127.0.0.1:59092"}, Topic: traceTopic, PurgeTopic: "nano.observability.agent-trace-purge.v1",
		GroupID: "nano-agent-trace-storage-v1", ClientID: "nano-agent-trace-processor-test",
		MaxPollRecords: 64, FetchMaxBytes: 2 * 1024 * 1024,
		FetchMaxWait: 100 * time.Millisecond, SessionTimeout: 10 * time.Second, RebalanceTimeout: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	consumer.Close()
}

func TestFranzConsumerPingWaitsForABrokerThatIsNotUpYet(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close() // nothing listens here: every connection is refused at once
	consumer, err := agenttraceprocessor.NewFranzConsumer(agenttraceprocessor.FranzConsumerConfig{
		Brokers: []string{address}, Topic: traceTopic, PurgeTopic: "nano.observability.agent-trace-purge.v1",
		GroupID: "nano-agent-trace-storage-v1", ClientID: "nano-agent-trace-processor-test",
		MaxPollRecords: 64, FetchMaxBytes: 2 * 1024 * 1024,
		FetchMaxWait: 100 * time.Millisecond, SessionTimeout: 10 * time.Second, RebalanceTimeout: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()

	const wait = 2500 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	startedAt := time.Now()
	if err := consumer.Ping(ctx); err == nil {
		t.Fatal("Ping succeeded with no broker")
	}
	if elapsed := time.Since(startedAt); elapsed < wait-200*time.Millisecond {
		t.Fatalf("Ping gave up after %s; it must keep retrying until its context ends", elapsed)
	}
}
