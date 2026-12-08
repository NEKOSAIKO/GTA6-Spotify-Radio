PS5_PAYLOAD_SDK ?= ../.tools/ps5-payload-sdk
include $(PS5_PAYLOAD_SDK)/toolchain/prospero.mk

CFLAGS := -Wall -Wextra -O2
TARGET := ../dist/vi-spotify.elf

all: $(TARGET)

$(TARGET): vi_spotify.c vsp_proto.h
	mkdir -p ../dist
	$(CC) $(CFLAGS) -o $@ vi_spotify.c

clean:
	rm -f $(TARGET)

.PHONY: all clean
