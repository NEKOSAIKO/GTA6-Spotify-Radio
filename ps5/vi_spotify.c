/*
 * vi-spotify.elf — Lightweight Spotify Radio receiver payload for GTA VI (PS5 PPSA38500)
 *
 * Bridges a LAN Spotify Connect companion app (TCP :9120, VSP1 protocol) directly into
 * VI-Patch's native Custom Radio pipeline:
 *   - Holds UDP 127.0.0.1:9118 (single-instance lock so VI-Patch won't spawn vi-radio.elf)
 *   - Listens UDP 127.0.0.1:9112 (receives R2/L2, L3+Left/Right, Pause/Resume, Vol from VI-Patch)
 *   - Injects 48kHz S16LE Stereo PCM into GTA VI's RI_STATE ring buffer (RVA 0xE7C6E00)
 *   - Updates radio wheel song title at RI_TITLE (RVA 0xE7C6CC0)
 *   - Hot-updates 128x128 RGBA album cover directly into VI-Patch's live wheel texture (IP_CUR)
 *   - Detects when player stops/resumes listening to Custom station and notifies companion
 *
 * Fully coexists with LPZ-Framegen + unmodified VI-Patch v1.9.5+.
 */

#include <arpa/inet.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <signal.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/sysctl.h>
#include <sys/time.h>
#include <sys/types.h>
#include <sys/user.h>
#include <time.h>
#include <unistd.h>

#include <ps5/kernel.h>
#include <ps5/klog.h>

#include "vsp_proto.h"

#define RADIO_DIR       "/data/vi-patch/radio"
#define COVERS_DIR      RADIO_DIR "/covers"
#define LOG_PATH        RADIO_DIR "/spotify.log"
#define PID_PATH        RADIO_DIR "/spotify.pid"
#define VIPATCH_LOG     "/data/vi-patch/payload.log"
#define STOP_FILE       RADIO_DIR "/spotify_stop.txt"
#define CMD_FILE        RADIO_DIR "/cmd.txt"
#define PLACEHOLDER_WAV RADIO_DIR "/spotify_placeholder.wav"

#define LOCK_PORT       9118
#define CTL_PORT        9112
#define LAN_PORT        VSP_DEFAULT_PORT

#define TITLE_ID        "PPSA38500"

/* VI-Patch v1.9.5 GTA VI (PPSA38500 v01.002.001 / 01.002.002) RVAs */
#define RI_STATE        0xE7C6E00u
#define RI_TITLE        0xE7C6CC0u
#define RI_MAGIC        0x44415249u /* "IRAD" */
#define RI_NFR          65536u      /* ring buffer capacity in stereo frames */
#define RI_BLK          0xC00u      /* cave header offset before PCM ring */
#define RI_HIGH         14400u      /* 0.30 s @ 48 kHz queued in game ring */

#define RVA_GAME_MS     0xAD9857Cu
#define RVA_PED         0xDCDBCB0u
#define RVA_ECS_STR     0xDCECE4Cu
#define RVA_ECS_WRD     0xDCECE58u
#define RVA_ECS_TBL     0xDCECE68u
#define ECS_SLOT_VEH    0x47u
#define VEH_FLAG_IN     0x20u

/* VI-Patch v3 live wheel icon & label hooks */
#define IP_CAVE         0xE802D00u
#define IP_CUR          (IP_CAVE + 0x88u)
#define IP_ENT_MIN      (IP_CAVE + 0xC0u)
#define IP_ENT_MAX      (IP_CAVE + 0x240u)

#define CAP_RES         0xE7C7180u
#define RI_LBL_A        0xE7C6D80u
#define RI_LBL_B        0xE7C6E80u
#define RI_LBL_VT       0xA3B7D20u /* 0xA7B7D20 - 0x400000 */

#define COVER_BYTES     (128u * 128u * 4u) /* 65536 bytes */

/* Staging PCM ring buffer in vi-spotify RAM (32768 stereo frames = 128 KB ~ 0.68 s) */
#define STAGE_NFR       32768u
#define STAGE_MASK      (STAGE_NFR - 1u)

typedef struct {
    char pad[45];
    char msg[3075];
} notify_t;

int sceKernelSendNotificationRequest(int, notify_t *, size_t, int);
int sceKernelGetAppInfo(pid_t pid, void *info);

struct ri_st {
    uint64_t mallocfn;
    uint64_t ring;
    uint32_t wpos;
    uint32_t rpos;
    uint32_t target;
    uint32_t clock;
    float    gain;
    uint32_t have;
    uint32_t lock;
    uint32_t ver;
};

/* ---------------- Logging & Time ---------------- */

static FILE *g_log;
static void vsp_send_log_line(const char *line);

static double now_s(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec + (double)ts.tv_nsec / 1e9;
}

static void L(const char *fmt, ...) {
    char buf[512];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(buf, sizeof buf, fmt, ap);
    va_end(ap);

    double t = now_s();
    if (g_log) {
        fprintf(g_log, "[%.3f] %s\n", t, buf);
        fflush(g_log);
    }
    klog_printf("[vi-spotify] %s\n", buf);
    vsp_send_log_line(buf);
}

static void notify(const char *fmt, ...) {
    notify_t n;
    memset(&n, 0, sizeof n);
    strcpy(n.msg, "VI-Spotify: ");
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(n.msg + strlen(n.msg), 2000, fmt, ap);
    va_end(ap);
    L("NOTE %s", n.msg);
    sceKernelSendNotificationRequest(0, &n, sizeof n, 0);
}

/* ---------------- GTA VI Process & Memory Access ---------------- */

static pid_t    g_gpid = -1;
static uint64_t g_gbase = 0x400000ull;
static uint64_t g_dmap = 0;
static uint64_t g_cr3 = 0;

static int title_of_pid(pid_t pid, char out[16]) {
    uint8_t info[0x100];
    memset(info, 0, sizeof info);
    if (sceKernelGetAppInfo(pid, info)) return -1;
    for (size_t i = 0; i + 9 <= sizeof info; i++) {
        size_t k;
        for (k = 0; k < 9; k++) {
            uint8_t c = info[i + k];
            if (k < 4 ? (c < 'A' || c > 'Z') : (c < '0' || c > '9')) break;
        }
        if (k == 9) {
            memcpy(out, info + i, 9);
            out[9] = 0;
            return 0;
        }
    }
    return -1;
}

static pid_t find_gta(void) {
    int mib[4] = {CTL_KERN, KERN_PROC, KERN_PROC_PROC, 0};
    size_t sz = 0;
    uint8_t *buf, *p;
    pid_t found = -1;
    char tid[16];
    if (sysctl(mib, 4, NULL, &sz, NULL, 0) || !(buf = malloc(sz))) return -1;
    if (sysctl(mib, 4, buf, &sz, NULL, 0)) {
        free(buf);
        return -1;
    }
    for (p = buf; p < buf + sz;) {
        struct kinfo_proc *ki = (struct kinfo_proc *)p;
        if (ki->ki_structsize <= 0) break;
        p += ki->ki_structsize;
        if (ki->ki_pid <= 0 || strncmp(ki->ki_comm, "eboot.bin", 9)) continue;
        if (!title_of_pid(ki->ki_pid, tid) && !strcmp(tid, TITLE_ID)) {
            found = ki->ki_pid;
            break;
        }
    }
    free(buf);
    return found;
}

static uint64_t eboot_base(pid_t pid) {
    uint32_t h = 0;
    if (kernel_dynlib_handle(pid, "eboot.bin", &h)) return 0x400000ull;
    intptr_t b = kernel_dynlib_mapbase_addr(pid, h);
    return b > 0 ? (uint64_t)b : 0x400000ull;
}

static uint64_t proc_cr3(pid_t pid) {
    intptr_t proc = kernel_get_proc(pid);
    if (!proc || !KERNEL_OFFSET_VMSPACE_VM_PMAP) return 0;
    uint64_t vms = (uint64_t)kernel_getlong(proc + KERNEL_OFFSET_PROC_P_VMSPACE);
    uint64_t d[2] = {0, 0};
    if (!vms || kernel_copyout((intptr_t)(vms + KERNEL_OFFSET_VMSPACE_VM_PMAP + 32), d, sizeof d)) return 0;
    g_dmap = d[0] - d[1];
    return d[1];
}

static uint64_t v2p(uint64_t va, uint64_t *lim) {
    if (!g_cr3 || !g_dmap) return (uint64_t)-1;
    uint64_t e = g_cr3 & 0x000ffffffffff000ull;
    for (int sh = 39; sh >= 12; sh -= 9) {
        e = (uint64_t)kernel_getlong((intptr_t)(g_dmap + e + ((va >> sh) & 0x1ff) * 8));
        if (!(e & 1)) return (uint64_t)-1;
        if ((e & 0x80) || sh == 12) {
            e &= (1ull << 52) - (1ull << sh);
            e |= va & ((1ull << sh) - 1);
            if (lim) *lim = (e | ((1ull << sh) - 1)) + 1;
            return e;
        }
        e &= 0x000ffffffffff000ull;
    }
    return (uint64_t)-1;
}

static int phys_rw(uint64_t va, void *buf, size_t len, int wr) {
    if (g_gpid < 0 || !g_cr3) return -1;
    uint8_t *p = (uint8_t *)buf;
    while (len) {
        uint64_t lim = 0, pa = v2p(va, &lim);
        if (pa == (uint64_t)-1) return -1;
        size_t c = (size_t)(lim - pa);
        if (c > len) c = len;
        if (!c || lim <= pa) return -1;
        int r = wr ? kernel_copyin(p, (intptr_t)(g_dmap + pa), c)
                   : kernel_copyout((intptr_t)(g_dmap + pa), p, c);
        if (r) return -1;
        va += c;
        p += c;
        len -= c;
    }
    return 0;
}

static int grd(uint64_t va, void *dst, size_t n) {
    if (g_gpid < 0 || !g_cr3) return 0;
    return phys_rw(va, dst, n, 0) == 0;
}

static int gwr(uint64_t va, const void *src, size_t n) {
    if (g_gpid < 0 || !g_cr3) return 0;
    return phys_rw(va, (void *)src, n, 1) == 0;
}

/* ---------------- VI-Patch Radio Inject & Cover ---------------- */

static uint64_t g_ri_ring = 0;
static uint32_t g_ri_w = 0;
static uint32_t g_ri_r = 0;
static uint32_t g_ri_flush = 0;
static uint32_t g_ri_under = 0;
static uint32_t g_ri_hits_last = 0;
static uint32_t g_ri_rpos_last = 0;
static int      g_ri_ready = 0;
static int      g_icon_ready = 0;
static int      g_in_veh = -1;

static int      g_volume = 100;
static int      g_user_paused = 0;
static int      g_auto_pause_away = 1;
static int      g_listening = 0;
static double   g_last_active_t = 0;

static char     g_ri_title[192] = "Spotify~n~GTA VI Radio~n~Waiting for phone...";
static uint8_t  g_cover_rgba[COVER_BYTES];
static int      g_has_cover = 0;
static int      g_cover_dirty = 0;
static uint64_t g_last_icon_mem = 0;

/* Staging PCM ring buffer (48kHz S16LE Stereo, 4 bytes/frame) */
static uint32_t g_stage_buf[STAGE_NFR];
static uint32_t g_stage_r = 0;
static uint32_t g_stage_w = 0;

static uint32_t stage_used(void) { return g_stage_w - g_stage_r; }
static uint32_t stage_free(void) { return STAGE_NFR - stage_used(); }
static void stage_clear(void) { g_stage_r = g_stage_w = 0; }

static void stage_push(const uint8_t *pcm, uint32_t frames) {
    if (!frames) return;
    if (frames > STAGE_NFR) {
        pcm += (frames - STAGE_NFR) * 4u;
        frames = STAGE_NFR;
    }
    uint32_t avail = stage_free();
    if (frames > avail) {
        /* Drop oldest stale PCM to never stall TCP control plane */
        g_stage_r += (frames - avail);
    }
    const uint32_t *src = (const uint32_t *)pcm;
    uint32_t rem = frames;
    while (rem) {
        uint32_t at = g_stage_w & STAGE_MASK;
        uint32_t k = STAGE_NFR - at;
        if (k > rem) k = rem;
        memcpy(g_stage_buf + at, src, k * 4u);
        g_stage_w += k;
        src += k;
        rem -= k;
    }
}

static size_t lbl_part(char *dst, size_t room, const char *s, size_t max) {
    size_t n = strlen(s);
    if (n > max) {
        n = max;
        while (n && ((unsigned char)s[n] & 0xC0u) == 0x80u) n--;
    }
    if (n >= room) n = room ? room - 1 : 0;
    size_t k = 0;
    for (size_t i = 0; i < n; i++) {
        char ch = s[i];
        if (ch == '~') ch = '-';
        else if ((unsigned char)ch < 0x20u) ch = ' ';
        dst[k++] = ch;
    }
    dst[k] = 0;
    return k;
}

static void ri_write_title(void) {
    if (g_gpid < 0) return;
    size_t n = strnlen(g_ri_title, sizeof g_ri_title - 1);
    char b[192];
    memcpy(b, g_ri_title, n);
    b[n] = 0;
    gwr(g_gbase + RI_TITLE, b, n + 1);
}

static void ri_write_gain(void) {
    if (g_gpid < 0 || !g_ri_ready) return;
    int v = g_volume < 0 ? 0 : (g_volume > 100 ? 100 : g_volume);
    float gn = (float)v / 100.0f / 32768.0f;
    gwr(g_gbase + RI_STATE + 0x20u, &gn, 4);
}

static void ri_do_flush(void) {
    stage_clear();
    if (g_gpid < 0 || !g_ri_ready) return;
    g_ri_flush++;
    gwr(g_gbase + RI_STATE + 0x40u, &g_ri_flush, 4);
}

static void set_meta(const char *station, const char *title, const char *artist) {
    char a[28], b[48], c[32];
    lbl_part(a, sizeof a, (station && station[0]) ? station : "Spotify", 18);
    lbl_part(b, sizeof b, (title && title[0]) ? title : "Spotify", 42);
    lbl_part(c, sizeof c, artist ? artist : "", 26);

    size_t k = (size_t)snprintf(g_ri_title, sizeof g_ri_title, "%s~n~%s", a, b);
    if (c[0] && k < sizeof g_ri_title) {
        snprintf(g_ri_title + k, sizeof g_ri_title - k, "~n~%s", c);
    }
    L("meta: %s | %s | %s", a, b, c);
    ri_write_title();
}

static void write_folders_txt(int has_cover) {
    FILE *f = fopen(RADIO_DIR "/folders.txt.tmp", "w");
    if (!f) return;
    fprintf(f, "1\n0|1|%d|Spotify\n", has_cover ? 1 : 0);
    fclose(f);
    rename(RADIO_DIR "/folders.txt.tmp", RADIO_DIR "/folders.txt");
}

static int adopt_non_english_label(void) {
    /*
     * VI-Patch v1.9.5 ri_label() refuses to take over the wheel label object when
     * the game's localized string is not English ("Custom\0illy Mud Club Radio"),
     * e.g. Chinese GTA VI ("Custom\0.地俱乐部电台"). Once obj+8 points to RI_LBL_A
     * (mine == 1), VI-Patch skips the English-only check and renders RI_TITLE +
     * live label refreshes natively!
     */
    if (g_gpid < 0) return 0;
    uint64_t obj = 0, vt = 0, str = 0;
    uint64_t a = g_gbase + RI_LBL_A, b = g_gbase + RI_LBL_B;
    if (!grd(g_gbase + CAP_RES, &obj, 8) || obj < 0x100000000ull || (obj & 7ull)) return 0;
    if (!grd(obj, &vt, 8) || vt != g_gbase + RI_LBL_VT) return 0;
    if (!grd(obj + 8u, &str, 8) || str < 0x100000000ull) return 0;
    if (str == a || str == b) return 1;

    char cur[8] = {0};
    if (!grd(str, cur, 7)) return 0;
    if (memcmp(cur, "Custom", 7) != 0) return 0;

    static const char init_txt[] = "Custom";
    if (!gwr(a, init_txt, sizeof init_txt)) return 0;
    if (!gwr(obj + 8u, &a, 8)) return 0;
    L("label: adopted localized wheel label obj=0x%llx (was str=0x%llx) -> RI_LBL_A",
      (unsigned long long)obj, (unsigned long long)str);
    return 1;
}

static int apply_live_cover(void) {
    uint64_t cur_ent = 0;
    if (!grd(g_gbase + IP_CUR, &cur_ent, 8)) return 0;
    if (cur_ent < g_gbase + IP_ENT_MIN || cur_ent >= g_gbase + IP_ENT_MAX) return 0;

    uint64_t ent[3] = {0, 0, 0}; /* grc, img, uitex */
    if (!grd(cur_ent, ent, sizeof ent)) return 0;
    uint64_t grc = ent[0];
    if (grc < 0x100000000ull || (grc & 7ull)) return 0;

    uint16_t wh[2] = {0, 0};
    uint16_t rc = 0;
    uint64_t mem = 0;
    if (!grd(grc + 0x38u, wh, 4) || wh[0] != 0x80u || wh[1] != 0x80u) return 0;
    if (!grd(grc + 0x46u, &rc, 2) || rc < 2u) return 0;
    if (!grd(grc + 0x18u, &mem, 8) || mem < 0x100000000ull || (mem & 0xFFull)) return 0;

    g_icon_ready = 1;
    if (!g_has_cover) return 1;
    if (!g_cover_dirty && mem == g_last_icon_mem) return 1;

    int bgra = (access(RADIO_DIR "/icon-bgra.txt", F_OK) == 0);
    static uint8_t upload[COVER_BYTES];
    memcpy(upload, g_cover_rgba, COVER_BYTES);
    if (bgra) {
        for (size_t i = 0; i < COVER_BYTES; i += 4) {
            uint8_t t = upload[i];
            upload[i] = upload[i + 2];
            upload[i + 2] = t;
        }
    }

    int ok = gwr(mem, upload, COVER_BYTES);
    if (ok) {
        g_cover_dirty = 0;
        g_last_icon_mem = mem;
        L("cover: live texture updated at 0x%llx%s", (unsigned long long)mem, bgra ? " (BGRA)" : "");
    } else {
        static double last_err_t = 0;
        double t = now_s();
        if (t - last_err_t >= 10.0) {
            last_err_t = t;
            L("cover: texture write failed at 0x%llx", (unsigned long long)mem);
        }
    }
    return 1;
}

static void save_and_apply_cover(const uint8_t *rgba, size_t len) {
    if (len != COVER_BYTES) return;
    memcpy(g_cover_rgba, rgba, COVER_BYTES);
    g_has_cover = 1;
    g_cover_dirty = 1;

    mkdir(COVERS_DIR, 0777);
    FILE *f = fopen(COVERS_DIR "/0.rgba.tmp", "wb");
    if (f) {
        if (fwrite(g_cover_rgba, 1, COVER_BYTES, f) == COVER_BYTES) {
            fclose(f);
            rename(COVERS_DIR "/0.rgba.tmp", COVERS_DIR "/0.rgba");
            write_folders_txt(1);
        } else {
            fclose(f);
        }
    }
    apply_live_cover();
}

static int check_in_vehicle(void) {
    uint64_t ped = 0, words = 0, tbl = 0, cbase = 0, cstride = 0;
    uint32_t id = 0, slots = 0, fl = 0;
    uint16_t w = 0;
    if (!grd(g_gbase + RVA_PED, &ped, 8) || !ped || !grd(ped + 0x9Cu, &id, 4)) return -1;
    if ((id & 0x3E0000u) != 0x60000u) return -1;
    if (!grd(g_gbase + RVA_ECS_STR, &slots, 4) || !grd(g_gbase + RVA_ECS_WRD, &words, 8) || !words) return -1;
    uint32_t idx = (id & 0x1FFFFu) * slots + ECS_SLOT_VEH;
    if (!grd(words + (uint64_t)idx * 2u, &w, 2)) return -1;
    if (w == 0xFFFFu) return 0;
    if (!grd(g_gbase + RVA_ECS_TBL, &tbl, 8) || !tbl) return -1;
    if (!grd(tbl + ECS_SLOT_VEH * 0x10u, &cbase, 8) || !grd(tbl + ECS_SLOT_VEH * 0x10u + 8u, &cstride, 8)) return -1;
    if (!grd(w * cstride + cbase + 0x10u, &fl, 4)) return -1;
    return (fl & VEH_FLAG_IN) ? 1 : 0;
}

/* ---------------- Ensure VI-Patch sees music present ---------------- */

static int is_audio_ext(const char *n) {
    const char *d = strrchr(n, '.');
    return d && (!strcasecmp(d, ".mp3") || !strcasecmp(d, ".flac") ||
                 !strcasecmp(d, ".wav") || !strcasecmp(d, ".ogg"));
}

static int dir_has_audio(const char *p) {
    DIR *d = opendir(p);
    if (!d) return 0;
    struct dirent *e;
    int found = 0;
    while (!found && (e = readdir(d))) {
        if (e->d_name[0] != '.' && is_audio_ext(e->d_name)) found = 1;
    }
    closedir(d);
    return found;
}

static void ensure_placeholder_and_files(void) {
    mkdir("/data/vi-patch", 0777);
    mkdir(RADIO_DIR, 0777);
    mkdir(COVERS_DIR, 0777);

    int has_music = dir_has_audio(RADIO_DIR);
    for (int u = 0; u < 8 && !has_music; u++) {
        char p[32];
        snprintf(p, sizeof p, "/mnt/usb%d/radio", u);
        if (dir_has_audio(p)) has_music = 1;
    }

    if (!has_music) {
        /* Write a valid tiny 48kHz stereo 16-bit silent WAV (256 frames = 1024 bytes audio) */
        FILE *f = fopen(PLACEHOLDER_WAV, "wb");
        if (f) {
            uint32_t data_sz = 1024;
            uint32_t riff_sz = 36 + data_sz;
            uint8_t hdr[44] = {
                'R','I','F','F',
                (uint8_t)(riff_sz), (uint8_t)(riff_sz >> 8), (uint8_t)(riff_sz >> 16), (uint8_t)(riff_sz >> 24),
                'W','A','V','E',
                'f','m','t',' ',
                16,0,0,0,          /* PCM fmt chunk size */
                1,0,               /* PCM format */
                2,0,               /* 2 channels */
                0x80,0xBB,0,0,     /* 48000 Hz */
                0x00,0xEE,0x02,0,  /* byte rate = 192000 */
                4,0,               /* block align = 4 */
                16,0,              /* bits per sample = 16 */
                'd','a','t','a',
                (uint8_t)(data_sz), (uint8_t)(data_sz >> 8), (uint8_t)(data_sz >> 16), (uint8_t)(data_sz >> 24)
            };
            uint8_t zeros[1024];
            memset(zeros, 0, sizeof zeros);
            fwrite(hdr, 1, sizeof hdr, f);
            fwrite(zeros, 1, sizeof zeros, f);
            fclose(f);
            L("created silent placeholder %s for VI-Patch", PLACEHOLDER_WAV);
        }
    }

    /* Load saved cover if present */
    FILE *cf = fopen(COVERS_DIR "/0.rgba", "rb");
    if (cf) {
        if (fread(g_cover_rgba, 1, COVER_BYTES, cf) == COVER_BYTES) {
            g_has_cover = 1;
            g_cover_dirty = 1;
        }
        fclose(cf);
    }
    write_folders_txt(g_has_cover);

    /* Read saved volume from radio.txt if available */
    FILE *rf = fopen(RADIO_DIR "/radio.txt", "r");
    if (rf) {
        char line[128];
        while (fgets(line, sizeof line, rf)) {
            if (!strncmp(line, "volume=", 7)) {
                int v = atoi(line + 7);
                if (v >= 0 && v <= 100) g_volume = v;
            }
        }
        fclose(rf);
    }
}

/* ---------------- LAN TCP Client & VSP1 Framing ---------------- */

static int      g_listen_fd = -1;
static int      g_client_fd = -1;
static uint16_t g_tx_seq = 0;
static int      g_should_exit = 0;

static uint8_t  g_rx_buf[sizeof(struct vsp_hdr) + VSP_MAX_PAYLOAD];
static size_t   g_rx_len = 0;

static void set_nonblock(int fd) {
    int fl = fcntl(fd, F_GETFL, 0);
    if (fl >= 0) fcntl(fd, F_SETFL, fl | O_NONBLOCK);
}

static int fd_readable(int fd) {
    if (fd < 0) return 0;
    fd_set rfds;
    FD_ZERO(&rfds);
    FD_SET(fd, &rfds);
    struct timeval tv = {0, 0};
    return select(fd + 1, &rfds, NULL, NULL, &tv) > 0 && FD_ISSET(fd, &rfds);
}

static int fd_writable(int fd, int timeout_ms) {
    if (fd < 0) return 0;
    fd_set wfds;
    FD_ZERO(&wfds);
    FD_SET(fd, &wfds);
    struct timeval tv;
    tv.tv_sec = timeout_ms / 1000;
    tv.tv_usec = (timeout_ms % 1000) * 1000;
    return select(fd + 1, NULL, &wfds, NULL, &tv) > 0 && FD_ISSET(fd, &wfds);
}

static void close_client(const char *reason) {
    if (g_client_fd >= 0) {
        L("lan: client disconnected (%s, errno=%d)", reason ? reason : "closed", errno);
        close(g_client_fd);
        g_client_fd = -1;
    }
    g_rx_len = 0;
    stage_clear();
}

static int g_in_log_send = 0;

static int send_all_nb(int fd, const void *data, size_t len) {
    const uint8_t *p = (const uint8_t *)data;
    size_t off = 0;
    int tries = 0;
    while (off < len) {
        if (!fd_writable(fd, 200)) return -1;
        ssize_t n = write(fd, p + off, len - off);
        if (n > 0) {
            off += (size_t)n;
            tries = 0;
            continue;
        }
        if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR)) {
            if (++tries > 20) return -1;
            usleep(1000);
            continue;
        }
        return -1;
    }
    return 0;
}

static void vsp_send(uint8_t type, const void *payload, uint32_t len) {
    if (g_client_fd < 0) return;
    struct vsp_hdr h;
    h.magic = VSP_MAGIC;
    h.type = type;
    h.flags = 0;
    h.seq = g_tx_seq++;
    h.len = len;
    if (send_all_nb(g_client_fd, &h, sizeof h) != 0 ||
        (len > 0 && send_all_nb(g_client_fd, payload, len) != 0)) {
        close_client("send failed");
    }
}

static void vsp_send_log_line(const char *line) {
    if (g_client_fd < 0 || g_in_log_send || !line || !line[0]) return;
    g_in_log_send = 1;
    size_t n = strlen(line);
    if (n > 500) n = 500;
    vsp_send(VSP_LOG, line, (uint32_t)n);
    g_in_log_send = 0;
}

static void vsp_send_cmd(uint8_t cmd_id, int32_t arg) {
    struct vsp_cmd c;
    memset(&c, 0, sizeof c);
    c.cmd_id = cmd_id;
    c.arg = arg;
    vsp_send(VSP_CMD, &c, sizeof c);
}

static uint32_t current_status_flags(void) {
    uint32_t f = 0;
    if (g_gpid >= 0) f |= VSP_ST_GTA_FOUND;
    if (g_ri_ready)  f |= VSP_ST_RI_READY;
    if (g_icon_ready) f |= VSP_ST_ICON_READY;
    if (g_listening) f |= VSP_ST_LISTENING;
    if (g_in_veh == 1) f |= VSP_ST_IN_VEHICLE;
    if (g_user_paused) f |= VSP_ST_USER_PAUSED;
    return f;
}

static void vsp_send_welcome(void) {
    struct vsp_welcome w;
    memset(&w, 0, sizeof w);
    w.proto_ver = VSP_PROTO_VER;
    w.app_ver = VSP_APP_VER;
    w.gta_pid = (int32_t)g_gpid;
    w.flags = current_status_flags();
    w.volume = (uint8_t)(g_volume < 0 ? 0 : (g_volume > 100 ? 100 : g_volume));
    vsp_send(VSP_WELCOME, &w, sizeof w);
}

static void vsp_send_status(void) {
    if (g_client_fd < 0) return;
    struct vsp_status st;
    memset(&st, 0, sizeof st);
    st.flags = current_status_flags();
    st.queued_frames = g_ri_ready ? (g_ri_w - g_ri_r) : 0;
    st.staging_frames = stage_used();
    st.rpos = g_ri_r;
    st.wpos = g_ri_w;
    st.underruns = g_ri_under;
    st.volume = (uint8_t)(g_volume < 0 ? 0 : (g_volume > 100 ? 100 : g_volume));
    vsp_send(VSP_STATUS, &st, sizeof st);
}

static void handle_vsp_packet(const struct vsp_hdr *h, const uint8_t *body) {
    switch (h->type) {
    case VSP_HELLO:
        if (h->len >= sizeof(struct vsp_hello)) {
            struct vsp_hello hl;
            memcpy(&hl, body, sizeof hl);
            g_auto_pause_away = hl.auto_pause_away ? 1 : 0;
            if (hl.init_vol <= 100) {
                g_volume = hl.init_vol;
                ri_write_gain();
            }
            L("lan: HELLO proto=%u auto_pause=%d vol=%d", hl.proto_ver, g_auto_pause_away, g_volume);
        }
        vsp_send_welcome();
        break;

    case VSP_PCM:
        if (h->len >= 4) {
            stage_push(body, h->len / 4u);
        }
        break;

    case VSP_FLUSH:
        L("lan: FLUSH");
        ri_do_flush();
        break;

    case VSP_META: {
        if (h->len > 0 && h->len <= 512) {
            char tmp[515];
            memcpy(tmp, body, h->len);
            tmp[h->len] = 0;
            tmp[h->len + 1] = 0;
            tmp[h->len + 2] = 0;
            const char *p0 = tmp;
            const char *p1 = p0 + strlen(p0) + 1;
            const char *p2 = (size_t)(p1 - tmp) < h->len ? (p1 + strlen(p1) + 1) : "";
            if ((size_t)(p1 - tmp) >= h->len) p1 = "";
            if ((size_t)(p2 - tmp) >= h->len) p2 = "";
            set_meta(p0, p1, p2);
        }
        break;
    }

    case VSP_COVER:
        if (h->len == COVER_BYTES) {
            save_and_apply_cover(body, COVER_BYTES);
        }
        break;

    case VSP_PLAYSTATE:
        if (h->len >= 1) {
            uint8_t ps = body[0];
            L("lan: playstate=%u", ps);
        }
        break;

    case VSP_SET_VOL:
        if (h->len >= 1) {
            int v = body[0] > 100 ? 100 : body[0];
            g_volume = v;
            ri_write_gain();
            L("lan: set_vol=%d", g_volume);
        }
        break;

    case VSP_PING:
        vsp_send(VSP_PONG, body, h->len <= 64 ? h->len : 64);
        break;

    case VSP_SHUTDOWN:
        L("lan: SHUTDOWN requested");
        g_should_exit = 1;
        break;

    default:
        L("lan: unknown pkt type=0x%02x len=%u", h->type, h->len);
        break;
    }
}

static void poll_lan(void) {
    if (g_listen_fd >= 0 && fd_readable(g_listen_fd)) {
        struct sockaddr_in ca;
        socklen_t cl = sizeof ca;
        int nfd = accept(g_listen_fd, (struct sockaddr *)&ca, &cl);
        if (nfd >= 0) {
            if (g_client_fd >= 0) close_client("replaced by new client");
            g_client_fd = nfd;
            set_nonblock(g_client_fd);
            int one = 1;
            setsockopt(g_client_fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof one);
            setsockopt(g_client_fd, SOL_SOCKET, SO_NOSIGPIPE, &one, sizeof one);
            int rcvbuf = 256 * 1024;
            setsockopt(g_client_fd, SOL_SOCKET, SO_RCVBUF, &rcvbuf, sizeof rcvbuf);
            uint8_t *ip = (uint8_t *)&ca.sin_addr.s_addr;
            L("lan: client connected from %u.%u.%u.%u:%u", ip[0], ip[1], ip[2], ip[3], ntohs(ca.sin_port));
            vsp_send_welcome();
        }
    }

    if (g_client_fd < 0) return;

    for (int iter = 0; iter < 32 && g_client_fd >= 0; iter++) {
        size_t need = sizeof(struct vsp_hdr);
        if (g_rx_len >= sizeof(struct vsp_hdr)) {
            struct vsp_hdr h;
            memcpy(&h, g_rx_buf, sizeof h);
            if (h.magic != VSP_MAGIC || h.len > VSP_MAX_PAYLOAD) {
                L("lan: bad frame magic=0x%08x len=%u", h.magic, h.len);
                close_client("protocol error");
                return;
            }
            need = sizeof(struct vsp_hdr) + h.len;
        }

        if (g_rx_len < need) {
            if (!fd_readable(g_client_fd)) break;
            ssize_t n = recv(g_client_fd, g_rx_buf + g_rx_len, need - g_rx_len, 0);
            if (n > 0) {
                g_rx_len += (size_t)n;
            } else if (n == 0) {
                close_client("peer EOF");
                return;
            } else {
                if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) break;
                close_client("recv error");
                return;
            }
        }

        if (g_rx_len >= sizeof(struct vsp_hdr)) {
            struct vsp_hdr h;
            memcpy(&h, g_rx_buf, sizeof h);
            if (h.magic != VSP_MAGIC || h.len > VSP_MAX_PAYLOAD) {
                close_client("protocol error");
                return;
            }
            size_t total = sizeof(struct vsp_hdr) + h.len;
            if (g_rx_len >= total) {
                handle_vsp_packet(&h, g_rx_buf + sizeof(struct vsp_hdr));
                g_rx_len = 0;
            } else {
                break;
            }
        }
    }
}

/* ---------------- VI-Patch UDP 9112 Control Receiver ---------------- */

static int g_ctl_fd = -1;

static void handle_ctl_cmd(const char *c, const struct sockaddr_in *from, socklen_t fl) {
    if (!strncmp(c, "status", 6)) {
        if (from && g_ctl_fd >= 0) {
            char a[256];
            int m = snprintf(a, sizeof a, "%s 1/1 vol %d mode car %s",
                             g_user_paused ? "paused" : "playing", g_volume, g_ri_title);
            sendto(g_ctl_fd, a, (size_t)m, 0, (const struct sockaddr *)from, fl);
        }
        return;
    }
    L("ctl: %s", c);
    if (!strncmp(c, "next", 4)) {
        ri_do_flush();
        vsp_send_cmd(VSP_CMD_NEXT, 0);
    } else if (!strncmp(c, "prev", 4)) {
        ri_do_flush();
        vsp_send_cmd(VSP_CMD_PREV, 0);
    } else if (!strncmp(c, "pause", 5)) {
        g_user_paused = 1;
        vsp_send_cmd(VSP_CMD_PAUSE, 0);
    } else if (!strncmp(c, "resume", 6)) {
        g_user_paused = 0;
        vsp_send_cmd(VSP_CMD_RESUME, 0);
    } else if (!strncmp(c, "vol", 3)) {
        int v = atoi(c + 3);
        if (v < 0) v = 0;
        if (v > 100) v = 100;
        g_volume = v;
        ri_write_gain();
        vsp_send_cmd(VSP_CMD_VOL, v);
    } else if (!strncmp(c, "folder", 6)) {
        int k = atoi(c + 6);
        vsp_send_cmd(VSP_CMD_FOLDER, k);
    } else if (!strncmp(c, "stop", 4)) {
        /*
         * IMPORTANT: VI-Patch sends "stop" on every GTA VI launch to restart vi-radio.elf.
         * We DO NOT exit here — keeping UDP 9118 locked prevents VI-Patch from launching
         * its built-in vi-radio.elf! Just flush and pause until game resumes.
         */
        L("ctl: stop ignored (staying resident on 9118 for Spotify)");
        ri_do_flush();
        vsp_send_cmd(VSP_CMD_PAUSE, 0);
    } else if (!strncmp(c, "kill", 4) || !strncmp(c, "quit", 4)) {
        L("ctl: explicit quit received");
        g_should_exit = 1;
    }
}

static void poll_ctl(void) {
    char c[128];
    struct sockaddr_in from;
    socklen_t fl = sizeof from;
    ssize_t n;
    while (g_ctl_fd >= 0 && fd_readable(g_ctl_fd) &&
           (n = recvfrom(g_ctl_fd, c, sizeof c - 1, 0, (struct sockaddr *)&from, &fl)) > 0) {
        c[n] = 0;
        while (n && (c[n - 1] == '\n' || c[n - 1] == '\r')) c[--n] = 0;
        handle_ctl_cmd(c, &from, fl);
        fl = sizeof from;
    }

    static double last_file_chk = 0;
    double t = now_s();
    if (t - last_file_chk >= 0.5) {
        last_file_chk = t;
        if (access(STOP_FILE, F_OK) == 0) {
            unlink(STOP_FILE);
            L("stop file detected, exiting");
            g_should_exit = 1;
            return;
        }
        FILE *f = fopen(CMD_FILE, "r");
        if (f) {
            if (!fgets(c, sizeof c, f)) c[0] = 0;
            fclose(f);
            unlink(CMD_FILE);
            size_t len = strlen(c);
            while (len && (c[len - 1] == '\n' || c[len - 1] == '\r')) c[--len] = 0;
            if (len) handle_ctl_cmd(c, NULL, 0);
        }
    }
}

/* ---------------- Game & RI_STATE Pump ---------------- */

static void poll_game_and_pump(void) {
    static double last_pid_chk = 0;
    static double last_veh_chk = 0;
    static double last_title_sync = 0;
    static double last_icon_chk = 0;
    double t = now_s();

    /* Find or re-verify GTA VI process every 2 seconds */
    if (g_gpid < 0 || t - last_pid_chk >= 2.0) {
        last_pid_chk = t;
        pid_t p = find_gta();
        if (p != g_gpid) {
            g_gpid = p;
            g_ri_ring = 0;
            g_ri_ready = 0;
            g_icon_ready = 0;
            g_last_icon_mem = 0;
            g_in_veh = -1;
            g_listening = 0;
            if (p >= 0) {
                g_gbase = eboot_base(p);
                g_cr3 = proc_cr3(p);
                L("game: GTA VI pid=%d base=0x%llx cr3=0x%llx", (int)p,
                  (unsigned long long)g_gbase, (unsigned long long)g_cr3);
            } else {
                g_cr3 = 0;
                L("game: GTA VI not running");
            }
        }
    }

    if (g_gpid < 0) return;

    /* Check vehicle flag & live icon periodically */
    if (t - last_veh_chk >= 0.5) {
        last_veh_chk = t;
        int v = check_in_vehicle();
        if (v >= 0 && v != g_in_veh) {
            g_in_veh = v;
            L("game: vehicle=%s", v ? "in" : "out");
        }
    }

    if (t - last_icon_chk >= 0.5) {
        last_icon_chk = t;
        adopt_non_english_label();
        apply_live_cover();
    }

    /* Read RI_STATE */
    struct ri_st st;
    if (!grd(g_gbase + RI_STATE, &st, sizeof st) || st.ver != RI_MAGIC || !st.ring) {
        if (g_ri_ready) {
            L("inject: RI_STATE lost or ring not ready");
            g_ri_ready = 0;
            g_ri_ring = 0;
        }
        return;
    }

    if (!g_ri_ready || st.ring != g_ri_ring) {
        g_ri_ring = st.ring;
        g_ri_ready = 1;
        g_ri_w = st.rpos;
        g_ri_r = st.rpos;
        g_ri_rpos_last = st.rpos;
        g_last_active_t = t;
        gwr(g_gbase + RI_STATE + 0x10u, &g_ri_w, 4);
        ri_write_gain();
        ri_write_title();
        L("inject: ring ready at 0x%llx rpos=%u target=0x%x",
          (unsigned long long)st.ring, st.rpos, st.target);
    }

    g_ri_r = st.rpos;
    uint32_t stats[4] = {0, 0, 0, 0};
    grd(g_gbase + RI_STATE + 0x30u, stats, sizeof stats);
    g_ri_under = stats[2];

    uint32_t queued = g_ri_w - st.rpos;
    if (queued > RI_NFR) {
        g_ri_w = st.rpos;
        gwr(g_gbase + RI_STATE + 0x10u, &g_ri_w, 4);
        queued = 0;
    }

    /* Detect whether GTA VI is actively consuming our Custom station audio */
    int active_now = (st.rpos != g_ri_rpos_last) || (stats[1] != g_ri_hits_last);
    if (active_now) {
        g_ri_rpos_last = st.rpos;
        g_ri_hits_last = stats[1];
        g_last_active_t = t;
        if (!g_listening) {
            g_listening = 1;
            L("broadcast: listener active on Custom");
            if (g_auto_pause_away) vsp_send_cmd(VSP_CMD_AWAY_RESUME, 0);
        }
    } else if (g_listening && (t - g_last_active_t > 1.5)) {
        g_listening = 0;
        L("broadcast: listener away (>1.5s idle)");
        if (g_auto_pause_away) vsp_send_cmd(VSP_CMD_AWAY_PAUSE, 0);
    }

    /* Periodically rewrite title in case game cleared BSS + log RI diagnostics */
    static double last_diag_t = 0;
    if (t - last_diag_t >= 5.0) {
        last_diag_t = t;
        char tchk[64] = {0};
        grd(g_gbase + RI_TITLE, tchk, sizeof tchk - 1);
        L("ri: ring=0x%llx w=%u r=%u q=%u target=%u gain=%.6f calls=%u hits=%u under=%u allocs=%u title=\"%s\"",
          (unsigned long long)st.ring, g_ri_w, st.rpos, queued, st.target, st.gain,
          stats[0], stats[1], stats[2], stats[3], tchk);
    }
    if (t - last_title_sync >= 15.0) {
        last_title_sync = t;
        ri_write_title();
    }

    /* Pump PCM from staging ring into GTA VI RI_STATE ring */
    if (!g_user_paused && queued < RI_HIGH && stage_used() > 0) {
        uint32_t room = RI_HIGH - queued;
        uint32_t avail = stage_used();
        uint32_t to_write = avail < room ? avail : room;
        if (to_write > 2048u) to_write = 2048u;

        while (to_write > 0) {
            uint32_t src_at = g_stage_r & STAGE_MASK;
            uint32_t dst_at = g_ri_w & (RI_NFR - 1u);
            uint32_t k = to_write;
            if (STAGE_NFR - src_at < k) k = STAGE_NFR - src_at;
            if (RI_NFR - dst_at < k) k = RI_NFR - dst_at;

            uint64_t dst_va = g_ri_ring + RI_BLK + (uint64_t)dst_at * 4u;
            int ok = gwr(dst_va, g_stage_buf + src_at, (size_t)k * 4u);
            if (!ok) {
                L("inject: ring write failed at 0x%llx", (unsigned long long)dst_va);
                g_ri_ring = 0;
                g_ri_ready = 0;
                return;
            }
            g_stage_r += k;
            g_ri_w += k;
            to_write -= k;
        }
        gwr(g_gbase + RI_STATE + 0x10u, &g_ri_w, 4);
    }
}

/* ---------------- Lock Acquisition (evicts vi-radio.elf if needed) ---------------- */

static int acquire_lock_port(void) {
    int s = socket(AF_INET, SOCK_DGRAM, 0);
    if (s < 0) return -1;

    struct sockaddr_in a;
    memset(&a, 0, sizeof a);
    a.sin_family = AF_INET;
    a.sin_port = htons(LOCK_PORT);
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);

    if (bind(s, (struct sockaddr *)&a, sizeof a) == 0) return s;

    /* Port 9118 is busy: send "stop" (for vi-radio.elf) and "kill" (for an older vi-spotify.elf) */
    L("lock port 9118 busy; stopping existing radio/spotify player on 9112");
    int cs = socket(AF_INET, SOCK_DGRAM, 0);
    if (cs >= 0) {
        struct sockaddr_in ca;
        memset(&ca, 0, sizeof ca);
        ca.sin_family = AF_INET;
        ca.sin_port = htons(CTL_PORT);
        ca.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        sendto(cs, "stop", 4, 0, (struct sockaddr *)&ca, sizeof ca);
        sendto(cs, "kill", 4, 0, (struct sockaddr *)&ca, sizeof ca);
        close(cs);
    }

    /* Also try killing previous vi-spotify PID if recorded */
    FILE *pf = fopen(PID_PATH, "r");
    if (pf) {
        int old_pid = 0;
        if (fscanf(pf, "%d", &old_pid) == 1 && old_pid > 10 && old_pid != (int)getpid()) {
            L("sending SIGKILL to previous vi-spotify pid %d", old_pid);
            kill((pid_t)old_pid, SIGKILL);
        }
        fclose(pf);
    }

    for (int i = 0; i < 30; i++) {
        usleep(50000);
        if (bind(s, (struct sockaddr *)&a, sizeof a) == 0) {
            L("acquired lock port 9118 after %d ms", (i + 1) * 50);
            return s;
        }
    }

    close(s);
    return -1;
}

/* ---------------- Main ---------------- */

int main(void) {
    signal(SIGPIPE, SIG_IGN);
    mkdir("/data/vi-patch", 0777);
    mkdir(RADIO_DIR, 0777);
    g_log = fopen(LOG_PATH, "w");
    L("vi-spotify v1.2.1 starting (pid=%d, LAN TCP :%d)", (int)getpid(), LAN_PORT);

    int lock_fd = acquire_lock_port();
    if (lock_fd < 0) {
        L("warning: port 9118 still busy; continuing in attach mode on fallback port");
    }

    FILE *pf = fopen(PID_PATH, "w");
    if (pf) {
        fprintf(pf, "%d\n", (int)getpid());
        fclose(pf);
    }

    ensure_placeholder_and_files();

    /* Bind UDP 127.0.0.1:9112 for VI-Patch control commands */
    g_ctl_fd = socket(AF_INET, SOCK_DGRAM, 0);
    if (g_ctl_fd >= 0) {
        int one = 1;
        setsockopt(g_ctl_fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
        struct sockaddr_in la;
        memset(&la, 0, sizeof la);
        la.sin_family = AF_INET;
        la.sin_port = htons(CTL_PORT);
        la.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        if (bind(g_ctl_fd, (struct sockaddr *)&la, sizeof la) != 0) {
            L("warning: failed to bind UDP 9112 (errno=%d)", errno);
            close(g_ctl_fd);
            g_ctl_fd = -1;
        } else {
            set_nonblock(g_ctl_fd);
        }
    }

    /* Bind LAN TCP 0.0.0.0:9125 (or fallback 9126 if 9125 is held by hung old instance) */
    g_listen_fd = socket(AF_INET, SOCK_STREAM, 0);
    if (g_listen_fd < 0) {
        notify("failed to create LAN socket");
        if (lock_fd >= 0) close(lock_fd);
        if (g_ctl_fd >= 0) close(g_ctl_fd);
        if (g_log) fclose(g_log);
        return 1;
    }
    int one = 1;
    setsockopt(g_listen_fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
    int bound_port = -1;
    struct sockaddr_in sa;
    memset(&sa, 0, sizeof sa);
    sa.sin_family = AF_INET;
    sa.sin_addr.s_addr = htonl(INADDR_ANY);
    for (int p = LAN_PORT; p <= LAN_PORT + 10; p++) {
        sa.sin_port = htons((uint16_t)p);
        if (bind(g_listen_fd, (struct sockaddr *)&sa, sizeof sa) == 0) {
            bound_port = p;
            break;
        }
    }
    if (bound_port < 0) {
        notify("failed to bind TCP :%d..%d (errno=%d)", LAN_PORT, LAN_PORT + 10, errno);
        close(g_listen_fd);
        if (lock_fd >= 0) close(lock_fd);
        if (g_ctl_fd >= 0) close(g_ctl_fd);
        if (g_log) fclose(g_log);
        return 1;
    }
    if (listen(g_listen_fd, 2) != 0) {
        notify("listen failed on :%d (errno=%d)", bound_port, errno);
        close(g_listen_fd);
        if (lock_fd >= 0) close(lock_fd);
        if (g_ctl_fd >= 0) close(g_ctl_fd);
        if (g_log) fclose(g_log);
        return 1;
    }
    set_nonblock(g_listen_fd);

    notify("Ready on TCP :%d (Custom Radio)", bound_port);

    double last_status_t = 0;

    while (!g_should_exit) {
        poll_ctl();
        poll_lan();
        poll_game_and_pump();

        double t = now_s();
        if (g_client_fd >= 0 && t - last_status_t >= 0.10) {
            last_status_t = t;
            vsp_send_status();
        }

        /* Sleep up to 8 ms via select() so incoming LAN/UDP packets wake us instantly */
        fd_set rfds;
        FD_ZERO(&rfds);
        int maxfd = -1;
        if (g_ctl_fd >= 0) {
            FD_SET(g_ctl_fd, &rfds);
            if (g_ctl_fd > maxfd) maxfd = g_ctl_fd;
        }
        if (g_listen_fd >= 0) {
            FD_SET(g_listen_fd, &rfds);
            if (g_listen_fd > maxfd) maxfd = g_listen_fd;
        }
        if (g_client_fd >= 0) {
            FD_SET(g_client_fd, &rfds);
            if (g_client_fd > maxfd) maxfd = g_client_fd;
        }

        struct timeval tv;
        tv.tv_sec = 0;
        tv.tv_usec = (stage_used() > 0 && g_ri_ready && !g_user_paused) ? 4000 : 10000;
        if (maxfd >= 0) {
            select(maxfd + 1, &rfds, NULL, NULL, &tv);
        } else {
            usleep(10000);
        }
    }

    ri_do_flush();
    close_client("shutdown");
    if (g_listen_fd >= 0) close(g_listen_fd);
    if (g_ctl_fd >= 0) close(g_ctl_fd);
    if (lock_fd >= 0) close(lock_fd);
    notify("Stopped");
    if (g_log) fclose(g_log);
    return 0;
}
