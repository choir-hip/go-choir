---
id: 20261224T0715Z-site-guests-return-freed-pages
recorded: 2026-12-24T07:15Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.8
settle_by: 2026-12-28T12:00Z
evidence_source: read-only reads on Node A after its follow job reaches this commit: systemctl show go-choir-vmctl -p Environment on Node A; /var/lib/go-choir/vm-state/<vm>/fc-config.json for a computer that cold-booted on Node A after the follow; and that guest's procmem balloon bound/reporting fields (internal/server/debug_memreturn.go) or /sys/bus/virtio/drivers/virtio_balloon/*/features bit 5
status: open
---
Within settle_by, Node A has followed this commit: Node A's go-choir-vmctl
environment contains VM_BALLOON_FREE_PAGE_REPORTING=1, and at least one
computer on Node A has cold-booted after that follow with a Firecracker
balloon device in its fc-config.json with amount_mib 0, deflate_on_oom true
and free_page_reporting true. On at least one such computer the guest
virtio_balloon driver is bound with VIRTIO_BALLOON_F_REPORTING (feature bit
5) negotiated, so pages the guest frees are reported and returned to the
host. Every computer that cold boots on Node A after the follow has that
balloon config. This claims only freed pages; guest page cache is not free
and is not promised to be returned.
