package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/huangxinxinyu/nano-notebook/internal/agentbatch"
	"github.com/huangxinxinyu/nano-notebook/internal/agenttraceprocessor"
	"github.com/huangxinxinyu/nano-notebook/internal/collector"
	"github.com/huangxinxinyu/nano-notebook/internal/objectstore"
	"github.com/huangxinxinyu/nano-notebook/internal/platform/metrics"
)

type config struct {
	ClickHouseAddr         []string
	ClickHouseDatabase     string
	ClickHouseUser         string
	ClickHousePassword     string
	ClickHouseMaxOpenConns int
	ClickHouseMaxIdleConns int
	ClickHouseDialTimeout  time.Duration
	Brokers                []string
	Topic                  string
	PurgeTopic             string
	PurgeProducerID        string
	QuarantineTopic        string
	GroupID                string
	ClientID               string
	ProducerIDPrefix       string
	MaxPollRecords         int
	FetchMaxBytes          int64
	FetchMaxWait           time.Duration
	SessionTimeout         time.Duration
	RebalanceTimeout       time.Duration
	ReplayStagingS3        objectstore.S3Config
	ReplayS3               objectstore.S3Config
	MetricsAddr            string
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	config, err := loadConfig(os.Getenv)
	if err != nil {
		slog.Error("Agent Trace Processor configuration invalid", "error", err)
		os.Exit(1)
	}
	if err := run(ctx, config); err != nil {
		slog.Error("Agent Trace Processor stopped with error", "error", err)
		os.Exit(1)
	}
}

func loadConfig(getenv func(string) string) (config, error) {
	value := func(key, fallback string) string {
		if result := strings.TrimSpace(getenv(key)); result != "" {
			return result
		}
		return fallback
	}
	parseInt := func(key string, fallback int64) (int64, error) {
		raw := value(key, strconv.FormatInt(fallback, 10))
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse %s: %w", key, err)
		}
		return parsed, nil
	}
	parseDuration := func(key string, fallback time.Duration) (time.Duration, error) {
		parsed, err := time.ParseDuration(value(key, fallback.String()))
		if err != nil {
			return 0, fmt.Errorf("parse %s: %w", key, err)
		}
		return parsed, nil
	}
	clickHouseMaxOpenConns, err := parseInt("NANO_CLICKHOUSE_MAX_OPEN_CONNS", 16)
	if err != nil {
		return config{}, err
	}
	clickHouseMaxIdleConns, err := parseInt("NANO_CLICKHOUSE_MAX_IDLE_CONNS", 8)
	if err != nil {
		return config{}, err
	}
	clickHouseDialTimeout, err := parseDuration("NANO_CLICKHOUSE_DIAL_TIMEOUT", 10*time.Second)
	if err != nil {
		return config{}, err
	}
	maxPollRecords, err := parseInt("NANO_AGENT_TRACE_PROCESSOR_MAX_POLL_RECORDS", 128)
	if err != nil {
		return config{}, err
	}
	fetchMaxBytes, err := parseInt("NANO_AGENT_TRACE_PROCESSOR_FETCH_MAX_BYTES", 8*1024*1024)
	if err != nil {
		return config{}, err
	}
	fetchMaxWait, err := parseDuration("NANO_AGENT_TRACE_PROCESSOR_FETCH_MAX_WAIT", 100*time.Millisecond)
	if err != nil {
		return config{}, err
	}
	sessionTimeout, err := parseDuration("NANO_AGENT_TRACE_PROCESSOR_SESSION_TIMEOUT", 15*time.Second)
	if err != nil {
		return config{}, err
	}
	rebalanceTimeout, err := parseDuration("NANO_AGENT_TRACE_PROCESSOR_REBALANCE_TIMEOUT", 5*time.Minute)
	if err != nil {
		return config{}, err
	}
	parseBool := func(key string) (bool, error) {
		parsed, err := strconv.ParseBool(value(key, "false"))
		if err != nil {
			return false, fmt.Errorf("parse %s: %w", key, err)
		}
		return parsed, nil
	}
	stagingUseTLS, err := parseBool("NANO_REPLAY_STAGING_S3_USE_TLS")
	if err != nil {
		return config{}, err
	}
	replayUseTLS, err := parseBool("NANO_REPLAY_S3_USE_TLS")
	if err != nil {
		return config{}, err
	}
	parsed := config{
		ClickHouseAddr:     strings.Split(value("NANO_CLICKHOUSE_ADDR", ""), ","),
		ClickHouseDatabase: value("NANO_CLICKHOUSE_DATABASE", "nano_observability"),
		ClickHouseUser:     value("NANO_CLICKHOUSE_USER", ""), ClickHousePassword: value("NANO_CLICKHOUSE_PASSWORD", ""),
		ClickHouseMaxOpenConns: int(clickHouseMaxOpenConns), ClickHouseMaxIdleConns: int(clickHouseMaxIdleConns),
		ClickHouseDialTimeout: clickHouseDialTimeout,
		Brokers:               strings.Split(value("NANO_KAFKA_BROKERS", ""), ","),
		Topic:                 value("NANO_AGENT_TRACE_TOPIC", "nano.observability.agent-trace.v1"),
		PurgeTopic:            value("NANO_AGENT_TRACE_PURGE_TOPIC", "nano.observability.agent-trace-purge.v1"),
		PurgeProducerID:       value("NANO_AGENT_TRACE_PURGE_PRODUCER_ID", "nano-worker"),
		QuarantineTopic:       value("NANO_AGENT_TRACE_QUARANTINE_TOPIC", "nano.observability.agent-trace-quarantine.v1"),
		GroupID:               value("NANO_AGENT_TRACE_PROCESSOR_GROUP_ID", "nano-agent-trace-storage-v1"),
		ClientID:              value("NANO_AGENT_TRACE_PROCESSOR_CLIENT_ID", "nano-agent-trace-processor"),
		ProducerIDPrefix:      value("NANO_AGENT_TRACE_PROCESSOR_PRODUCER_ID_PREFIX", "nano-"),
		MaxPollRecords:        int(maxPollRecords), FetchMaxBytes: fetchMaxBytes, FetchMaxWait: fetchMaxWait,
		SessionTimeout: sessionTimeout, RebalanceTimeout: rebalanceTimeout,
		ReplayStagingS3: objectstore.S3Config{
			Endpoint: value("NANO_REPLAY_STAGING_S3_ENDPOINT", ""), AccessKeyID: value("NANO_REPLAY_STAGING_S3_ACCESS_KEY_ID", ""),
			SecretAccessKey: value("NANO_REPLAY_STAGING_S3_SECRET_ACCESS_KEY", ""), Bucket: value("NANO_REPLAY_STAGING_S3_BUCKET", ""),
			Region: value("NANO_REPLAY_STAGING_S3_REGION", "us-east-1"), UseTLS: stagingUseTLS, Credentials: value("NANO_S3_CREDENTIALS", objectstore.CredentialsStatic),
		},
		ReplayS3: objectstore.S3Config{
			Endpoint: value("NANO_REPLAY_S3_ENDPOINT", ""), AccessKeyID: value("NANO_REPLAY_S3_ACCESS_KEY_ID", ""),
			SecretAccessKey: value("NANO_REPLAY_S3_SECRET_ACCESS_KEY", ""), Bucket: value("NANO_REPLAY_S3_BUCKET", ""),
			Region: value("NANO_REPLAY_S3_REGION", "us-east-1"), UseTLS: replayUseTLS, Credentials: value("NANO_S3_CREDENTIALS", objectstore.CredentialsStatic),
		},
		MetricsAddr: value("NANO_AGENT_TRACE_PROCESSOR_METRICS_ADDR", "0.0.0.0:9096"),
	}
	clickHouseInvalid := len(parsed.ClickHouseAddr) == 0 || strings.TrimSpace(parsed.ClickHouseAddr[0]) == "" || parsed.ClickHouseDatabase == "" ||
		parsed.ClickHouseUser == "" || parsed.ClickHousePassword == "" || parsed.ClickHouseMaxOpenConns < 1 ||
		parsed.ClickHouseMaxOpenConns > 256 || parsed.ClickHouseMaxIdleConns < 0 ||
		parsed.ClickHouseMaxIdleConns > parsed.ClickHouseMaxOpenConns || parsed.ClickHouseDialTimeout <= 0
	if clickHouseInvalid ||
		len(parsed.Brokers) == 0 || strings.TrimSpace(parsed.Brokers[0]) == "" || parsed.Topic == "" || parsed.PurgeTopic == "" ||
		parsed.PurgeTopic == parsed.Topic || parsed.PurgeProducerID == "" || parsed.QuarantineTopic == "" ||
		parsed.GroupID == "" || parsed.ClientID == "" || parsed.ProducerIDPrefix == "" || parsed.MaxPollRecords < 1 ||
		parsed.FetchMaxBytes < 1 || parsed.FetchMaxWait <= 0 || parsed.SessionTimeout <= 0 || parsed.RebalanceTimeout <= 0 ||
		!parsed.ReplayStagingS3.Complete() || !parsed.ReplayS3.Complete() || parsed.MetricsAddr == "" {
		return config{}, errors.New("Agent Trace Processor configuration is incomplete or inconsistent")
	}
	return parsed, nil
}

func run(ctx context.Context, config config) error {
	metricsRegistry := metrics.NewRegistry()
	metricsCatalog := metrics.NewCatalog(metricsRegistry)
	metricsServer := metrics.NewAdminServer(config.MetricsAddr, metricsRegistry)
	go func() {
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Agent Trace Processor metrics listener failed", "error", err)
		}
	}()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = metricsServer.Shutdown(shutdownCtx)
	}()
	stagingObjects, err := objectstore.NewS3Store(config.ReplayStagingS3)
	if err != nil {
		return err
	}
	replayObjects, err := objectstore.NewS3Store(config.ReplayS3)
	if err != nil {
		return err
	}
	if err := errors.Join(stagingObjects.CheckReady(ctx), replayObjects.CheckReady(ctx)); err != nil {
		return err
	}
	connection, err := clickhouse.Open(&clickhouse.Options{
		Addr: config.ClickHouseAddr,
		Auth: clickhouse.Auth{
			Database: config.ClickHouseDatabase,
			Username: config.ClickHouseUser,
			Password: config.ClickHousePassword,
		},
		Compression:     &clickhouse.Compression{Method: clickhouse.CompressionZSTD},
		DialTimeout:     config.ClickHouseDialTimeout,
		MaxOpenConns:    config.ClickHouseMaxOpenConns,
		MaxIdleConns:    config.ClickHouseMaxIdleConns,
		ConnMaxLifetime: time.Hour,
		BlockBufferSize: 10,
	})
	if err != nil {
		return fmt.Errorf("open Agent Trace Processor ClickHouse: %w", err)
	}
	defer connection.Close()
	if err := pingUntilReady(ctx, connection.Ping); err != nil {
		return fmt.Errorf("ping Agent Trace Processor ClickHouse: %w", err)
	}
	if err := collector.RunClickHouseMigrations(ctx, connection); err != nil {
		return fmt.Errorf("migrate Agent Trace Processor ClickHouse: %w", err)
	}
	clickHouseStore, err := collector.NewClickHouseStoreWithReplay(connection, stagingObjects, replayObjects)
	if err != nil {
		return err
	}
	var store collector.Store = clickHouseStore.WithMetrics(metricsCatalog)
	ingestor, err := collector.NewIngestor(collector.IngestorConfig{ProducerIDPrefix: config.ProducerIDPrefix, Store: store})
	if err != nil {
		return err
	}
	purgeStore, ok := store.(collector.PurgeStore)
	if !ok {
		return errors.New("Agent Trace Processor Store does not support purge")
	}
	purger, err := collector.NewPurger(collector.PurgerConfig{ProducerID: config.PurgeProducerID, Store: purgeStore})
	if err != nil {
		return err
	}
	consumer, err := agenttraceprocessor.NewFranzConsumer(agenttraceprocessor.FranzConsumerConfig{
		Brokers: config.Brokers, Topic: config.Topic, PurgeTopic: config.PurgeTopic, GroupID: config.GroupID, ClientID: config.ClientID,
		MaxPollRecords: config.MaxPollRecords, FetchMaxBytes: config.FetchMaxBytes, FetchMaxWait: config.FetchMaxWait,
		SessionTimeout: config.SessionTimeout, RebalanceTimeout: config.RebalanceTimeout,
		Metrics: metricsCatalog,
	})
	if err != nil {
		return err
	}
	defer consumer.Close()
	quarantineProducer, err := agentbatch.NewFranzKafkaProducer(agentbatch.FranzKafkaConfig{
		Brokers: config.Brokers, ClientID: config.ClientID + "-quarantine",
		MaxBufferedRecords: 1_000, MaxBufferedBytes: 8 * 1024 * 1024,
		DeliveryTimeout: 10 * time.Second, Linger: 5 * time.Millisecond,
	})
	if err != nil {
		return err
	}
	defer quarantineProducer.Close()
	// Both Pings retry, so bound them: the broker may still be booting.
	readyCtx, cancelReady := context.WithTimeout(ctx, agentbatch.DefaultKafkaTraceReadinessTimeout)
	err = errors.Join(consumer.Ping(readyCtx), quarantineProducer.Ping(readyCtx))
	cancelReady()
	if err != nil {
		return err
	}
	quarantine, err := agenttraceprocessor.NewKafkaQuarantineWriter(agenttraceprocessor.KafkaQuarantineConfig{
		Topic: config.QuarantineTopic, Producer: quarantineProducer,
	})
	if err != nil {
		return err
	}
	processor, err := agenttraceprocessor.New(agenttraceprocessor.Config{
		Topic: config.Topic, Ingestor: ingestor, PurgeTopic: config.PurgeTopic, Purger: purger,
		Quarantine: quarantine, Metrics: metricsCatalog,
	})
	if err != nil {
		return err
	}
	runner, err := agenttraceprocessor.NewRunner(agenttraceprocessor.RunnerConfig{
		Consumer: consumer, Handler: processor, RetryBackoff: 250 * time.Millisecond,
		Metrics:     metricsCatalog,
		ReportError: func(err error) { slog.Error("Agent Trace processing failed", "error", err) },
	})
	if err != nil {
		return err
	}
	slog.Info("Agent Trace Processor started", "topic", config.Topic, "group_id", config.GroupID, "brokers", config.Brokers, "store", "clickhouse")
	return runner.Run(ctx)
}

// pingUntilReady retries ping every second for up to the Kafka readiness
// budget. Right after a host boot ClickHouse refuses connections for a while.
func pingUntilReady(ctx context.Context, ping func(context.Context) error) error {
	readyCtx, cancel := context.WithTimeout(ctx, agentbatch.DefaultKafkaTraceReadinessTimeout)
	defer cancel()
	for {
		err := ping(readyCtx)
		if err == nil {
			return nil
		}
		select {
		case <-readyCtx.Done():
			return err
		case <-time.After(time.Second):
		}
	}
}
