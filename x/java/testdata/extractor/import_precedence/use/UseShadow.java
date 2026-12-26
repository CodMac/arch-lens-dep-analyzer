package use;

import java.util.function.Function;
import java.util.function.Supplier;
import pa.Outer.Inner;
import pa.Target;

public class UseShadow {
  private Target field;

  public Target make() {
    return field;
  }

  public void run(Target param) {
    Target local = new Target();
    local.hi();
    field.hi();
    param.hi();
    Target.staticHi();
    Object o = (Target) param;
    ((Target) o).hi();
    new Target().hi();
    Function<Target, String> f = Target::hi;
    Supplier<Target> s = Target::new;
    Inner n = new Inner();
    n.innerHi();
  }
}
