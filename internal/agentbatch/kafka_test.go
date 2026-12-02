package agentbatch_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/huangxinxinyu/nano-notebook/internal/agentbatch"
)

func TestNewFranzKafkaProducerValidatesBoundedConfiguration(t *testing.T) {
	if _, err := agentbatch.NewFranzKafkaProducer(agentbatch.FranzKafkaConfig{}); err == nil {
		t.Fatal("empty Kafka configuration was accepted")
	}
	producer, err := agentbatch.NewFranzKafkaProducer(agentbatch.FranzKafkaConfig{
		Brokers: []string{"127.0.0.1:9092"}, ClientID: "nano-test-producer",
		MaxBufferedRecords: 1_000, MaxBufferedBytes: 4 * 1024 * 1024,
		DeliveryTimeout: 5 * time.Second, Linger: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	producer.Close()
}

func TestFranzKafkaProducerPingWaitsForABrokerThatIsNotUpYet(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close() // nothing listens here: every connection is refused at once
	producer, err := agentbatch.NewFranzKafkaProducer(agentbatch.FranzKafkaConfig{
		Brokers: []string{address}, ClientID: "nano-test-producer",
		MaxBufferedRecords: 1_000, MaxBufferedBytes: 4 * 1024 * 1024,
		DeliveryTimeout: 5 * time.Second, Linger: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()

	const wait = 2500 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	startedAt := time.Now()
	if err := producer.Ping(ctx); err == nil {
		t.Fatal("Ping succeeded with no broker")
	}
	if elapsed := time.Since(startedAt); elapsed < wait-200*time.Millisecond {
		t.Fatalf("Ping gave up after %s; it must keep retrying until its context ends", elapsed)
	}
}
