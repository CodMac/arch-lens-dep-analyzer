struct EXTENDED_OVERLAPPED { EXTENDED_OVERLAPPED(int f, void* cb)
 : callback(cb), func(f) { } void* callback; int func; };
