/*
 * Copyright 2026 Alexandre Mahdhaoui
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <linux/bpf.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>

#include <bpf/bpf_helpers.h>

static void *look_up(void *map, const void *key);
static long remember(void *map, const void *key, const void *value,
                     __u64 flags);
static void *reserve_report(void *ring, __u64 size, __u64 flags);
static void submit_report(void *report, __u64 flags);
static __s64 add_words(__be32 *from, __u32 from_size, __be32 *to,
                       __u32 to_size, __wsum seed);

#undef SEC
#define SEC(name)
#undef bpf_printk
#define bpf_printk(...) 0
#define bpf_map_lookup_elem look_up
#define bpf_map_update_elem remember
#define bpf_ringbuf_reserve reserve_report
#define bpf_ringbuf_submit submit_report
#define bpf_csum_diff add_words

#include "udplb_kern.c"

volatile const config_t config = {
    .port = 12345,
    .lookup_table_size = 7,
    .mac = {0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f},
};

static __u32 looked_up_slot;
static __u32 only_backend_index;
static backend_spec_t only_backend;
static assignment_t report;
static int is_reported;

static void *look_up(void *map, const void *key) {
    if (map == &lookup_table_a || map == &lookup_table_b) {
        looked_up_slot = *(const __u32 *)key;
        return &only_backend_index;
    }
    if (map == &backend_list_a || map == &backend_list_b)
        return &only_backend;
    return NULL;
}

static long remember(void *map, const void *key, const void *value,
                     __u64 flags) {
    return 0;
}

static void *reserve_report(void *ring, __u64 size, __u64 flags) {
    return &report;
}

static void submit_report(void *submitted, __u64 flags) { is_reported = 1; }

static __s64 add_words(__be32 *from, __u32 from_size, __be32 *to,
                       __u32 to_size, __wsum seed) {
    __s64 sum = seed;
    for (__u32 i = 0; i < to_size / 4; i++)
        sum += to[i];
    return sum;
}

static void print_bytes(const void *start, int count) {
    for (int i = 0; i < count; i++)
        printf("%02x", ((const unsigned char *)start)[i]);
}

int main(int argc, char **argv) {
    const int headers =
        sizeof(struct ethhdr) + sizeof(struct iphdr) + sizeof(struct udphdr);
    unsigned char *packet = mmap(NULL, 4096, PROT_READ | PROT_WRITE,
                                 MAP_PRIVATE | MAP_ANONYMOUS | MAP_32BIT, -1, 0);
    if (packet == MAP_FAILED || argc != 2)
        return 1;

    struct ethhdr *ethh = (struct ethhdr *)packet;
    struct iphdr *iph = (struct iphdr *)(ethh + 1);
    struct udphdr *udph = (struct udphdr *)(iph + 1);
    int length = strlen(argv[1]) / 2;
    for (int i = 0; i < length; i++)
        sscanf(argv[1] + 2 * i, "%2hhx", packet + headers + i);

    ethh->h_proto = htons(ETH_P_IP);
    iph->ttl = 64;
    iph->protocol = IPPROTO_UDP;
    udph->dest = htons(12345);
    only_backend.ip = inet_addr("10.0.0.10");
    only_backend.port = 8080;

    struct xdp_md ctx = {
        .data = (__u32)(long)packet,
        .data_end = (__u32)(long)(packet + headers + length),
    };
    int action = udplb(&ctx);

    printf("%s ", action == XDP_TX ? "forwarded" : "passed");
    print_bytes(&iph->daddr, 4);
    printf(" ");
    print_bytes(&udph->dest, 2);
    printf(" ");
    if (is_reported)
        print_bytes(&report.session_id, 16);
    printf(" %u\n", looked_up_slot);
    return 0;
}
