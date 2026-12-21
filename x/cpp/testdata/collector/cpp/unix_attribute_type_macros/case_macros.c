struct thread {
  int tid;
  CK_LIST_ENTRY(thread) pool_ent;
};

typedef PH_STAILQ_HEAD(list_head, thread)
  thread_list_t;

struct block {
  unsigned seqno CK_CC_CACHELINE;
  char pad[8];
};

struct pool {
  struct wait consumer CK_CC_CACHELINE;
  int stop;
};

static HEAD(list_head, pool) all_pools = LIST_HEAD_INITIALIZER(all_pools);

static CK_STACK_CONTAINER(struct thread,
  thread_linkage, thread_from_stack)

int after_container(void) { return 0; }
