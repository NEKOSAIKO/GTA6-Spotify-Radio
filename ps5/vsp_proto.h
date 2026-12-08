#pragma once
#include <stdint.h>

#define VSP_MAGIC       0x31505356u /* "VSP1" little-endian */
#define VSP_PROTO_VER   1u
#define VSP_APP_VER     0x00010202u /* v1.2.2: crash-free native Spotify wheel icon */
#define VSP_DEFAULT_PORT 9125
#define VSP_MAX_PAYLOAD  131072u

/* Companion -> PS5 */
#define VSP_HELLO       0x01u
#define VSP_PCM         0x02u
#define VSP_FLUSH       0x03u
#define VSP_META        0x04u
#define VSP_COVER       0x05u
#define VSP_PLAYSTATE   0x06u
#define VSP_SET_VOL     0x07u
#define VSP_PING        0x08u
#define VSP_SHUTDOWN    0x0Fu

/* PS5 -> Companion */
#define VSP_WELCOME     0x81u
#define VSP_CMD         0x82u
#define VSP_STATUS      0x83u
#define VSP_LOG         0x84u
#define VSP_PONG        0x88u

/* VSP_CMD.cmd_id */
#define VSP_CMD_NEXT        1u
#define VSP_CMD_PREV        2u
#define VSP_CMD_PAUSE       3u
#define VSP_CMD_RESUME      4u
#define VSP_CMD_VOL         5u
#define VSP_CMD_FOLDER      6u
#define VSP_CMD_AWAY_PAUSE  7u
#define VSP_CMD_AWAY_RESUME 8u

/* VSP_STATUS.flags bits */
#define VSP_ST_GTA_FOUND    (1u << 0)
#define VSP_ST_RI_READY     (1u << 1)
#define VSP_ST_ICON_READY   (1u << 2)
#define VSP_ST_LISTENING    (1u << 3)
#define VSP_ST_IN_VEHICLE   (1u << 4)
#define VSP_ST_USER_PAUSED  (1u << 5)

#pragma pack(push, 1)

struct vsp_hdr {
    uint32_t magic;
    uint8_t  type;
    uint8_t  flags;
    uint16_t seq;
    uint32_t len;
};

struct vsp_hello {
    uint32_t proto_ver;
    uint32_t flags;
    uint8_t  init_vol;        /* 0..100, or 0xFF = keep PS5 volume */
    uint8_t  auto_pause_away; /* 0 = off, 1 = send AWAY_PAUSE/AWAY_RESUME */
    uint8_t  reserved[6];
};

struct vsp_welcome {
    uint32_t proto_ver;
    uint32_t app_ver;
    int32_t  gta_pid;
    uint32_t flags;
    uint8_t  volume;
    uint8_t  reserved[7];
};

struct vsp_cmd {
    uint8_t  cmd_id;
    uint8_t  reserved[3];
    int32_t  arg;
};

struct vsp_status {
    uint32_t flags;
    uint32_t queued_frames;
    uint32_t staging_frames;
    uint32_t rpos;
    uint32_t wpos;
    uint32_t underruns;
    uint8_t  volume;
    uint8_t  reserved[7];
};

#pragma pack(pop)
