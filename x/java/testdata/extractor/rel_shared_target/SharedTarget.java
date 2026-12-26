package st;

class Base {
    Base() {
    }
}

class Child extends Base {
    Child() {
        super();
    }
}

class MyEx extends RuntimeException {
    MyEx(String m) {
        super(m);
    }
}

@interface MyAnno {
}

@MyAnno
class Annotated {
    void fail() {
        throw new MyEx("boom");
    }
}
