package letters;

import java.util.function.Function;
import java.util.function.Supplier;

public class LetterUse {
  private A field;

  public A make() {
    return field;
  }

  public void run(A param) {
    A local = new A();
    local.hi();
    field.hi();
    param.hi();
    A.staticHi();
    Object o = (A) param;
    ((A) o).hi();
    new A().hi();
    Function<A, String> f = A::hi;
    Supplier<A> s = A::new;
    Box<A> box = new Box<>();
    box.wrapped().value().hi();
  }
}
