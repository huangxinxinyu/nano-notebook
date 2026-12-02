.PHONY: bootstrap migrate seed start stop health reset test-go test-web test-web-reader test-document-renderer test-source-map-parser test-eval-scripts ci-changes

bootstrap:
	scripts/bootstrap

migrate:
	scripts/migrate

seed:
	scripts/seed

start:
	scripts/start

stop:
	scripts/stop

health:
	scripts/health

reset:
	scripts/reset

test-go:
	scripts/test-go

test-web:
	scripts/test-web

test-web-reader:
	scripts/test-web-reader

test-document-renderer:
	scripts/test-document-renderer

test-source-map-parser:
	scripts/test-source-map-parser

test-eval-scripts:
	scripts/test-eval-scripts

ci-changes:
	scripts/ci-changes origin/main
