UNAME_S := $(shell uname -s)

ifeq ($(OS),Windows_NT)
PLUGIN_EXT := dll
else ifeq ($(UNAME_S),Darwin)
PLUGIN_EXT := dylib
else
PLUGIN_EXT := so
endif

OUTPUT_DIR := ../../plugins
PLUGIN_NAME := redact
TARGET := $(OUTPUT_DIR)/$(PLUGIN_NAME).$(PLUGIN_EXT)

.PHONY: all build clean test

all: build

build:
	mkdir -p $(OUTPUT_DIR)
	go build -buildmode=c-shared -o $(TARGET) .
	rm -f $(OUTPUT_DIR)/$(PLUGIN_NAME).h
	@echo "Built plugin: $(TARGET)"

test:
	go test -v .

clean:
	rm -f $(OUTPUT_DIR)/$(PLUGIN_NAME).so $(OUTPUT_DIR)/$(PLUGIN_NAME).dylib $(OUTPUT_DIR)/$(PLUGIN_NAME).dll $(OUTPUT_DIR)/$(PLUGIN_NAME).h
