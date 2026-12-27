/* SPDX-License-Identifier: MIT */
/* The POSIX stream port's socket send. It is private to the port, so the source is
 * included rather than linked. */
#include "../ports/posix/stream_mbedtls.c"

#include <signal.h>

#include "unity.h"

void setUp(void) {}
void tearDown(void) {}

/* A broker that drops the connection must not end the program: the second write to
 * such a socket raises SIGPIPE, whose default action is to kill the process. */
static void test_sending_on_a_dropped_connection_fails_without_a_signal(void)
{
    const unsigned char byte = 0;
    mbedtls_net_context net;
    int fds[2];
    signal(SIGPIPE, SIG_DFL);
    TEST_ASSERT_EQUAL(0, socketpair(AF_UNIX, SOCK_STREAM, 0, fds));
    net.fd = fds[0];
#ifdef SO_NOSIGPIPE
    stop_sigpipe(net.fd);
#endif
    TEST_ASSERT_EQUAL(1, tcp_send(&net, &byte, 1));
    close(fds[1]);
    TEST_ASSERT_EQUAL(MBEDTLS_ERR_NET_CONN_RESET, tcp_send(&net, &byte, 1));
    TEST_ASSERT_EQUAL(MBEDTLS_ERR_NET_CONN_RESET, tcp_send(&net, &byte, 1));
    close(fds[0]);
}

int main(void)
{
    UNITY_BEGIN();
    RUN_TEST(test_sending_on_a_dropped_connection_fails_without_a_signal);
    return UNITY_END();
}
