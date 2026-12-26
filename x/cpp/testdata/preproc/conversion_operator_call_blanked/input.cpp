struct S {
  operator bool() const;
  bool neg() const { return !operator bool(); }
};
