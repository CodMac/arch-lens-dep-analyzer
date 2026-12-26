struct S {
    int value;
    S &
    operator=(const S &other) { return *this; }
    int tail;
};
