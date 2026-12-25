SHELL := /bin/bash
ROOT := $(abspath $(dir $(lastword $(MAKEFILE_LIST))))
LP_ENV ?= $(ROOT)/.linepilot/env
LP_RUNTIME ?= $(ROOT)/.linepilot/runtime
export LP_ENV LP_RUNTIME

.PHONY: setup build demo demo-foreground stop test benchmark benchmark-regenerate

setup:
	bash scripts/setup.sh

build:
	bash scripts/build.sh

demo: build
	bash scripts/run_demo.sh

demo-foreground:
	bash scripts/run_foreground.sh

stop:
	bash scripts/stop_demo.sh

test:
	bash scripts/test_all.sh

benchmark:
	bash scripts/run_benchmark.sh

benchmark-regenerate:
	bash scripts/regenerate_benchmark.sh
