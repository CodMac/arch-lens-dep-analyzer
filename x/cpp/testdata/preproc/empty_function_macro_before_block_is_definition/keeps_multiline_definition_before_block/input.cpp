static void invalidateIncrblobCursors(
  Btree *p,
  int x
){
  p->x = x;
}
