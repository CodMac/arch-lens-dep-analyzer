package accessors;

import lombok.Getter;
import lombok.Setter;

public class StaticAccessors {
    @Getter
    @Setter
    private static String label;

    public String read() {
        return StaticAccessors.getLabel();
    }

    public void write(String v) {
        StaticAccessors.setLabel(v);
    }
}
