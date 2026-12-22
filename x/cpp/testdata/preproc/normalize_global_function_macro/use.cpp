struct Buffer {
    void swap(Buffer &other) {
        (void)other;
    }
};

void caller(Buffer &a, Buffer &b) {
    a.swap(b);
}
