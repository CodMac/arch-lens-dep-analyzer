package p;

class CrossA {
    int a;

    CrossA() {
    }

    static class Helper {
        void ha() {
        }
    }

    void m() {
        Helper h = new Helper();
        h.ha();
    }
}
