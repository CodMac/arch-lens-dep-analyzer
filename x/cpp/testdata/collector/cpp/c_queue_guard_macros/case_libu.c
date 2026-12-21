#define LIST_HEAD(name, type) \
  struct name { struct type *lh_first; }
#define LIST_ENTRY(type) \
  struct { struct type *le_next; }
#define TAILQ_ENTRY(type) \
  struct { struct type *tqe_next; }
#define dbg_ifb(expr) if ((expr))
#define nop_return_if(expr, err) do { if (expr) return err; } while (0)
#define dbg_return_sif(expr, err) do { if (expr) return err; } while (0)
#define u_vm_page_sz sysconf(1)

struct hmap_s {
  LIST_HEAD(u_hmap_e_s, u_hmap_o_s) *hmap;
  TAILQ_ENTRY(u_hmap_q_s) next;
};

typedef LIST_HEAD(, test_dep_s) TD;

int guard(int x) {
  dbg_ifb (x == 0) return -1;
  dbg_ifb (x == 1)
  {
    return 1;
  }
  nop_return_if (x == 2, );
  dbg_return_sif (u_vm_page_sz, /* nothing */);
  return 0;
}

struct complex_s {
  float _Complex v;
};

int after_all(void) {
  size_t pg = (size_t) u_vm_page_sz;
  return (int)pg;
}
