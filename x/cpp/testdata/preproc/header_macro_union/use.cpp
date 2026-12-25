#include "macros.h"

void write_line(int);

void demo() {
    BLOCK_SCOPE_(int values = 0) write_line(values);
    CHECK_(values == 0);
}
