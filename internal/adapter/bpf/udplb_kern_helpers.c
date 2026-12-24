/*
 * Copyright 2025 Alexandre Mahdhaoui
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

// clang-format off
//go:build ignore
#include <bpf/bpf_endian.h>
#include <linux/bpf.h>
// clang-format on

#include <bpf/bpf_helpers.h>
#include <linux/if_ether.h>
#include <linux/in.h>
#include <linux/ip.h>
#include <linux/tcp.h>
#include <linux/udp.h>

#define UDPLB_PACKET_PREFIX_IN_NETWORK_ORDER bpf_htonl(0x55554944)

struct __attribute__((packed)) udpdata {
    __u32 prefix;
    __u128 session_id;
};

static __always_inline _Bool must_loadbalance(void *data, void *data_end,
                                              __u32 lb_addr, __u16 lb_port) {
    struct ethhdr *ethh = data;
    if ((void *)(ethh + 1) > data_end)
        return 0;

    if (ethh->h_proto != bpf_htons(ETH_P_IP))
        return 0;

    struct iphdr *iph = (struct iphdr *)(ethh + 1);
    if ((void *)(iph + 1) > data_end)
        return 0;

    if (iph->daddr != lb_addr)
        return 0;

    if (iph->protocol != IPPROTO_UDP)
        return 0;

    struct udphdr *udph = (struct udphdr *)(iph + 1);
    if ((void *)(udph + 1) > data_end)
        return 0;

    if (udph->dest != bpf_htons(lb_port))
        return 0;

    struct udpdata *udpd = (struct udpdata *)(udph + 1);
    if ((void *)(udpd + 1) > data_end)
        return 0;

    if (udpd->prefix != UDPLB_PACKET_PREFIX_IN_NETWORK_ORDER)
        return 0;

    bpf_printk("[MLBDBG] MATCH: daddr=0x%x port=%d", iph->daddr,
               bpf_ntohs(udph->dest));
    return 1;
}

static __always_inline __u16 csum(__u32 *hdr, __u32 size) {
    __s64 csum = bpf_csum_diff(0, 0, hdr, size, 0);

    for (int i = 0; i < 4; i++) {
        csum = (csum & 0xffff) + (csum >> 16);
    }

    return ~csum;
}

static __always_inline __u16 iphdr_csum(struct iphdr *iph) {
    iph->check = 0;
    return csum((__u32 *)iph, sizeof(struct iphdr));
}

static __always_inline __u16 udphdr_csum(struct udphdr *udph) {
    udph->check = 0;
    return csum((__u32 *)udph, sizeof(struct udphdr));
}

#define hash_modulo(x, y, z) fast_hash((const char *)&(x), sizeof(y)) % z

static __always_inline __u32 fast_hash(const char *str, __u32 len) {
    __u32 hash = 0;
    for (int i = 0; i < len; i++)
        hash = (*str++) + (hash << 6) + (hash << 16) - hash;

    return hash;
}

static __always_inline void debug_recv(struct ethhdr *ethh, struct iphdr *iph) {
    __u32 daddr = bpf_ntohl(iph->daddr);
    __u32 saddr = bpf_ntohl(iph->saddr);

    bpf_printk("[RECV] saddr: %d.%d.%d.%d",
               (saddr >> 24) & 0xFF, (saddr >> 16) & 0xFF, (saddr >> 8) & 0xFF,
               (saddr) & 0xFF);

    bpf_printk("[RECV] daddr: %d.%d.%d.%d",
               (daddr >> 24) & 0xFF, (daddr >> 16) & 0xFF, (daddr >> 8) & 0xFF,
               (daddr) & 0xFF);

    bpf_printk("[RECV] h_source: %x:%x:%x:%x:%x:%x", ethh->h_source[0],
               ethh->h_source[1], ethh->h_source[2], ethh->h_source[3],
               ethh->h_source[4], ethh->h_source[5]);

    bpf_printk("[RECV] h_dest: %x:%x:%x:%x:%x:%x", ethh->h_dest[0],
               ethh->h_dest[1], ethh->h_dest[2], ethh->h_dest[3],
               ethh->h_dest[4], ethh->h_dest[5]);
}

static __always_inline void debug_forw(struct ethhdr *ethh, struct iphdr *iph) {
    __u32 daddr = bpf_ntohl(iph->daddr);
    __u32 saddr = bpf_ntohl(iph->saddr);

    bpf_printk("[SEND] saddr: %d.%d.%d.%d",
               (saddr >> 24) & 0xFF, (saddr >> 16) & 0xFF, (saddr >> 8) & 0xFF,
               (saddr) & 0xFF);

    bpf_printk("[SEND] daddr: %d.%d.%d.%d",
               (daddr >> 24) & 0xFF, (daddr >> 16) & 0xFF, (daddr >> 8) & 0xFF,
               (daddr) & 0xFF);

    bpf_printk("[SEND] h_dest: %x:%x:%x:%x:%x:%x", ethh->h_dest[0],
               ethh->h_dest[1], ethh->h_dest[2], ethh->h_dest[3],
               ethh->h_dest[4], ethh->h_dest[5]);
}
