int num_axes();
void f(int x) {
  CHECK_LE(num_axes(), 4)
      << "msg";
}
