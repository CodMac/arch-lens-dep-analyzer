struct Param {
    template <typename U>
    typename std::enable_if_t<true, Param &>
    operator=(const char *value) {
        return *this;
    }
};

void use(Param &p) {
    p.operator=(nullptr);
}
