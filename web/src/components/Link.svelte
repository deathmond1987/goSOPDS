<script>
  import { navigate } from '../router.js'

  let { href, children, ...rest } = $props()

  function onclick(e) {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return
    e.preventDefault()
    navigate(href)
  }
</script>

<a {href} onclick={onclick} {...rest}>{@render children()}</a>
