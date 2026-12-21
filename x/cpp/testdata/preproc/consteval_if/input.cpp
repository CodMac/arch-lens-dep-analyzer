void f() {
    if consteval {
        g();
    }
    if ! consteval {
        h();
    }
    // if consteval in line comment must stay
    const char* s = "if consteval";
    const char* t = "a\"if consteval\"";
    /*
     * if consteval in block comment
     */
}
