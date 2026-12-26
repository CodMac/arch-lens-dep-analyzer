package com.example.lombok;

import lombok.Builder;
import lombok.Getter;
import lombok.Setter;
import lombok.experimental.Accessors;

@Getter
@Setter
public class AccessorEdgeCases {
    private boolean is;
    private boolean isA;
    private boolean isURL;
    private boolean is_active;
    private boolean isActive;
    private Boolean isEnabled;
    private boolean[] flags;

    @Getter
    @Setter
    private static String staticField;

    @Builder
    public static class Buildable {
        private boolean isOn;
    }

    @Getter
    @Setter
    @Accessors(chain = true)
    public static class Chained {
        private boolean isReady;
    }
}
